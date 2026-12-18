## MODIFIED Requirements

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

## ADDED Requirements

### Requirement: 重复申请防护

平台 MUST 在 CreateRequest 落库前检查目标是否重复：同一 (catalog_item, env, team) 已存在资源栈，或已存在非终态工单时，MUST 拒绝并返回 STATE_CONFLICT + failed_precondition，消息指明已存在的资源栈或进行中的工单。幂等重放（同一身份、同一目录项、同一表单）MUST 优先于该检查。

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
