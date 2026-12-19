# lifecycle-api Specification

## Purpose
TBD - created by archiving change w3-api-rbac-identity. Update Purpose after archive.
## Requirements
### Requirement: LifecycleService handler（工单 CRUD + plan/apply/approve/reject 薄包装 orchestrator）

平台 MUST 在 `server/api/connect/lifecycle.go` 实现 LifecycleService handler（proto 已定义）。handler 是薄包装：每个 RPC（CreateRequest / GetRequest / ListRequests / CancelRequest / StartPlan / StartApply / ApproveRequest / RejectRequest）注入 Pipeline（orchestrator W2-06）+ ApprovalEngine + RequestRepo，只做 proto↔Go 转换 + 鉴权透传，业务逻辑下沉 orchestrator。CreateRequest 同步建单（状态 `submitted`）后异步推进（调 Pipeline.Execute）。

handler 返回给客户端的错误消息 MUST 经过本机路径脱敏，服务端日志保留原文。CreateRequest MUST 执行重复申请防护（见 request-orchestration）。ListStacks 与 ListUpstreamStacks 返回的每个 Stack MUST 携带输出、资源清单和最近一次工单 ID；尚未采集时这些字段为空。ListStacks 返回的 Stack 还 MUST 填上 `created_at` / `updated_at`（RFC3339），资源清单的"部署于"列取自 `created_at`。

#### Scenario: CreateRequest 同步建单触发 pipeline

- **WHEN** 调用 `CreateRequest(catalog_item_id, input_values, owner_team_id)` 且鉴权通过（subject 有 `request` action）
- **THEN** 同步写入 requests（status=`submitted`，actor=resolved identity）
- **AND** 异步触发 Pipeline.Execute（状态转换 submitted→generating→planning）
- **AND** 返回 request_id

#### Scenario: ApproveRequest 使状态转入 applying

- **WHEN** 调用 `ApproveRequest(request_id)` 且当前状态=`pending_approval` 且 approver 属于 owner_team
- **THEN** 调 ApprovalEngine.Decide（decision=approved）
- **AND** 状态从 `pending_approval` → `applying`
- **AND** 异步触发 Pipeline.Execute 进入 applying 阶段

#### Scenario: GetRequest/ListRequests 透传 orchestrator 状态

- **WHEN** 调用 `GetRequest(request_id)` 或 `ListRequests(filter)`
- **THEN** 从 RequestRepo 读取工单 + 当前状态 + 最近 request_events
- **AND** 返回 proto Response（无状态副作用）

#### Scenario: 同步错误消息脱敏

- **WHEN** plan 或 destroy 失败，且原始错误文本包含服务器本机的绝对路径
- **THEN** 返回客户端的消息只保留路径的末段
- **AND** 服务端日志记录原始错误

#### Scenario: ListStacks 携带资源清单

- **WHEN** 已部署栈的输出与资源清单已采集
- **THEN** ListStacks 返回的对应 Stack 带有 outputs、resources 与 last_request_id
- **AND** `created_at` / `updated_at` 为该栈的创建时间与最近更新时间（RFC3339）

### Requirement: 表单输入允许清单

`CreateRequest` MUST 只接受表单 schema（`form_schema_json`）里声明的键，以及平台合并的 `__upstream_*` 键。出现其他键时 MUST 返回 SCHEMA_INVALID + invalid_argument，消息列出多余的字段，且不落库。表单 schema 无法解析时跳过这项校验并记日志。

#### Scenario: 提交了表单未暴露的字段

- **WHEN** 以某个目录项提交申请，其表单 schema 不含 `create`，而输入里有 `create=false`
- **THEN** 返回 SCHEMA_INVALID + invalid_argument，消息包含 `create`
- **AND** requests 不新增行

#### Scenario: 上游选择键不受影响

- **WHEN** 输入含平台合并的 `__upstream_vpc_id`
- **THEN** 正常建单

### Requirement: 敏感值密封落库且不回显

`CreateRequest` MUST 对模块契约里标记 `sensitive` 的变量值先密封再写入 `form_values_json`。密封格式为 `secbox:v1:<base64>`，由 `core/secrets` 的 `Box` 以 AES-GCM 产生，附加认证数据绑定变量名。幂等用的 `form_hash` MUST 仍按明文计算。`GetRequest`、`ListRequests` 返回的表单值里，敏感变量 MUST 为空串。

#### Scenario: 提交敏感字段

- **WHEN** 以 ECS 目录项提交，输入含 `password` 的明文
- **THEN** 落库的 `form_values_json` 里 `password` 是以 `secbox:v1:` 开头的密文
- **AND** `form_hash` 与按明文计算的值相同

#### Scenario: 接口不回显

- **WHEN** 调用 `GetRequest` 或 `ListRequests` 取回该工单
- **THEN** 返回的表单值里 `password` 为空串

#### Scenario: 同一明文的两次提交命中幂等

- **WHEN** 同一身份对同一目录项以完全相同的表单（含密码）重复提交
- **THEN** 返回原工单

### Requirement: 表单必填校验以 schema 的 required 为准

`CreateRequest` MUST 在表单 schema 的 `required` 列出的字段取值为空时返回 SCHEMA_INVALID + invalid_argument，消息列出缺失的字段；不在 `required` 里的字段 MUST NOT 被要求填写。`required` 由目录项发布时按模块契约生成（没有默认值的变量）。表单 schema 无法解析时跳过这项校验并记日志。

#### Scenario: 缺少必填字段

- **WHEN** 目录项的表单 schema 的 `required` 含 `instance_type`，提交时该字段为空
- **THEN** 返回 SCHEMA_INVALID + invalid_argument，消息包含 `instance_type`
- **AND** requests 不新增行

#### Scenario: 可选字段留空

- **WHEN** 提交时 `description`、`key_name` 这类不在 `required` 里的字段为空或未提交
- **THEN** 正常建单

#### Scenario: 与前端一致

- **WHEN** 前端按同一份表单 schema 校验通过并提交
- **THEN** 后端的必填校验同样通过
