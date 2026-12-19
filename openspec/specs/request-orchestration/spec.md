# request-orchestration Specification

## Purpose
TBD - created by archiving change w2-orchestrator. Update Purpose after archive.
## Requirements
### Requirement: 工单状态机（19 状态 + 合法转换）

平台 MUST 在 `server/core/orchestrator/` 实现 StateMachine。StateMachine 是纯函数 `Transition(current, event) → (new, error)`，不查 DB。Phase 1 主链路：`submitted→generating→planning→plan_ready→pending_approval→applying→reconciling→succeeded`。异常分支：`failed_retryable`/`failed_terminal`/`rejected`/`cancelled`/`expired`/`waiting_manual`。非法转换 MUST 返回错误。

#### Scenario: 主链路合法转换

- **WHEN** Transition("submitted", SubmitEvent)
- **THEN** 返回 "generating", nil
- **AND** Transition("generating", GenDoneEvent) 返回 "planning", nil
- **AND** Transition("planning", PlanDoneEvent) 返回 "plan_ready", nil

#### Scenario: 非法转换报错

- **WHEN** Transition("succeeded", SubmitEvent)
- **THEN** 返回 "", error（succeeded 是终态，不能转换）

#### Scenario: 异常分支

- **WHEN** Transition("generating", GenFailEvent)
- **THEN** 返回 "failed_retryable", nil

### Requirement: 流水线串接（codegen→plan→审批→apply→reconcile）

平台 MUST 实现 Pipeline，通过接口注入依赖（CodeGenerator/TerramateRunner/WorkspaceManager/RequestRepo/EventLogger）。Execute(ctx, requestID) 按当前状态执行对应阶段，每阶段完成后状态机转换 + request_events 记录。

reconciling 阶段 MUST 在 apply 成功后采集 Terraform 输出与资源清单，脱敏后保存到对应 stacks 行，并记录最近一次工单。采集失败 MUST 记录一条 request_events，且不改变工单结果（仍进入 succeeded）。

#### Scenario: generating 阶段执行

- **WHEN** Pipeline.Execute(ctx, requestID) 且当前状态 = "generating"
- **THEN** 调 CodeGenerator.Generate → FileSet
- **AND** 调 WorkspaceManager.WriteFiles（stub 或真实实现）
- **AND** 状态转换为 generating→planning
- **AND** 写一条 request_events

#### Scenario: planning 阶段执行

- **WHEN** 当前状态 = "planning"
- **THEN** 调 TerramateRunner.RunPlan
- **AND** 状态转换为 planning→plan_ready

#### Scenario: applying 阶段执行

- **WHEN** 当前状态 = "applying"（审批通过后）
- **THEN** 调 TerramateRunner.RunApplySavedPlan
- **AND** 状态转换为 applying→reconciling→succeeded

#### Scenario: reconciling 阶段采集资源清单

- **WHEN** 当前状态 = "reconciling" 且 apply 已成功
- **THEN** 执行 `terraform output -json` 与 `terraform state pull`
- **AND** 输出（标记 sensitive 的打码）与资源清单（仅保留白名单属性）写入 stacks 行
- **AND** stacks 行记录最近一次工单
- **AND** 状态转换为 reconciling→succeeded

#### Scenario: 采集失败不改变结果

- **WHEN** reconciling 阶段 `terraform output -json` 或 `terraform state pull` 执行失败
- **THEN** 写一条 request_events 说明采集失败
- **AND** 工单仍转换为 succeeded

### Requirement: Phase 1 单门审批（pre-apply 或签）

平台 MUST 实现 ApprovalService。Phase 1 单 pre-apply 门：`pending_approval` 状态时，owner_team 的任一成员可 Approve（→applying）或 Reject（→rejected）。不做会签/条件/超时/多级（Phase 2）。

#### Scenario: 审批通过

- **WHEN** ApprovalService.Approve(ctx, requestID, approverID) 且 approverID 属于 owner_team
- **THEN** 写 approval_decisions（decision=approved）
- **AND** 状态从 pending_approval → applying

#### Scenario: 审批拒绝

- **WHEN** ApprovalService.Reject(ctx, requestID, approverID, reason)
- **THEN** 写 approval_decisions（decision=rejected）
- **AND** 状态从 pending_approval → rejected

#### Scenario: 非审批人被拒绝

- **WHEN** approverID 不属于 owner_team
- **THEN** 返回权限错误

### Requirement: request_events 审计记录

平台 MUST 在每次状态转换写一条 request_events（request_id/from_status/to_status/actor/context_json/occurred_at）。

#### Scenario: 状态转换记录

- **WHEN** 状态从 generating 转为 planning
- **THEN** request_events 新增一行：from=generating, to=planning, actor=system

### Requirement: 重复申请防护

平台 MUST 在 CreateRequest 落库前检查目标是否重复：同一目标——(catalog_item, env, tenant, team) 四元组，即同一资源栈路径——已存在资源栈，或已存在非终态工单时，MUST 拒绝并返回 STATE_CONFLICT + failed_precondition，消息指明已存在的资源栈或进行中的工单。幂等重放（同一身份、同一目录项、同一表单）MUST 优先于该检查。

#### Scenario: 已有资源栈时拒绝

- **WHEN** team=1、env=dev、catalog_item=VPC 已有 stacks 行，再次以不同表单值申请
- **THEN** 返回 STATE_CONFLICT + failed_precondition，提示到资源清单查看或先销毁再申请
- **AND** requests 不新增行

#### Scenario: 已有进行中工单时拒绝

- **WHEN** 同目标存在状态不是 succeeded / failed_terminal / cancelled / rejected 的工单
- **THEN** 返回 STATE_CONFLICT，消息包含该工单号

#### Scenario: 幂等重放优先

- **WHEN** 同一身份、同一目录项、同一表单值重复提交并命中幂等键
- **THEN** 返回原工单
- **AND** 不触发重复申请检查

#### Scenario: 失败或取消后可重新申请

- **WHEN** 同目标只有 failed_terminal / cancelled / rejected 的历史工单，且没有资源栈
- **THEN** 允许新建工单

### Requirement: 敏感值在执行期注入

`ResolvePlanCtx` MUST 解封本工单的敏感值放进 `PlanCtx.SecretVars`（变量名到明文的映射）。`PlanApplyRunner` MUST 在 plan、apply、destroy 三条路径上把每个有值的敏感变量以 `TF_VAR_<name>` 注入 terraform 子进程的环境；没有提供值的敏感变量不注入。`PlanCtx` MUST NOT 以任何形式进入日志或错误消息。

#### Scenario: 带密码的工单执行 plan

- **WHEN** 工单的 `password` 是密封值，状态进入 planning
- **THEN** 子进程环境含 `TF_VAR_password`，值为解封后的明文
- **AND** 该值只出现在子进程环境，不写入工作区的任何文件

#### Scenario: 未提供敏感值

- **WHEN** 工单没有提供 `password`
- **THEN** 子进程环境不含 `TF_VAR_password`

#### Scenario: 解封失败

- **WHEN** 密文被篡改，或主密钥与密封时不一致
- **THEN** `ResolvePlanCtx` 返回错误，工单按既有的 plan 阶段失败路径处理
- **AND** 错误消息不含密文内容

#### Scenario: 销毁同样注入

- **WHEN** 对带敏感值的栈执行销毁
- **THEN** destroy 子进程的环境同样含 `TF_VAR_<name>`

