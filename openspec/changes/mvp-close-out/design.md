## 01-背景与现状

平台有四个事实源：元数据库（申请、审批、授权）、Git 钉住的 commit（代码）、Terraform state（资源）、云账单（成本）。工单在 `server/core/orchestrator` 的 Pipeline 里推进，apply 成功后进入 reconciling 阶段，目前这一阶段只做两件事：往 `stacks` 表写一行指针（`server/data/repo/lifecycle.go` 的 `RecordStack`），把生成代码推到执行仓库。

由此产生的现状：
- `stacks` 行只有组件、环境、团队、路径、commit，没有输出值和资源清单。资源清单页只能显示一行标签，提案承诺的"回写资源信息"没有落地。
- 模块注册时声明的依赖不经校验直接入库；补声明接口却接了校验。同一个规则两个入口只堵了一个。
- 同团队、同环境、同目录项可以反复申请，栈路径相同，后一次会覆盖前一次。
- 对 W19–W32 的两轴评审共 34 条属实发现（主提案 `assess/code-review-w19-w32-20261218.md`）。
- 真实云上只验证了 VPC、VSwitch、安全组；ECS 九次申请全部在 apply 阶段失败，nat-gateway 从未申请。

约束：不改 Terramate；proto 只做向后兼容的追加；按设计属 Phase 2 的能力（OIDC、RBAC、容器执行器、审批 DSL、异步执行）不在本 change。

## 02-目标与非目标

**目标**（验收清单，与主提案 §43 一致）：
- M1 五个已注册模块各自在真实云上走通 申请 → 审批 → apply → 销毁。
- M2 申请表单只让用户决定必须由用户决定的字段；上游依赖从已部署资源中选择（W11 已实现，本次只验证）。
- M3 申请后能看进度、看结果、看资源（输出值、资源清单、关联工单与 commit）。
- M4 手册每个功能点一对一验证通过。
- M5 两轴评审的属实发现全部修复，且修复带测试。

**非目标**：身份认证与 RBAC、容器化执行器、审批 DSL、异步执行；抽象与接口隔离的调整；前端重新设计（换 UI 库）。这三项在 MVP 之后另行立项。

## 03-决策

### D46 — 依赖治理校验只有一个规则源
- **决策**：`registry.ValidateDependencyDeclarations` 是唯一的规则源。注册（`RegisterModule`）与补声明（`AddModuleDependencies`）都调用它，校验失败时不写入任何依赖，并返回可用 `errors.Is` 识别的 sentinel（`registry.ErrInvalidDependencyDeclarations`，用 `%w` 包装）。
- **备选**：维持现状（只有补声明校验）——规则会随入口漂移，评审已证实自引用能从注册路径入库。

### D47 — 重复申请在落库前拦截
- **决策**：`CreateRequest` 在幂等重放判断之后、落库之前检查同一（目录项、环境、团队）是否已有资源栈或非终态工单；命中则返回 `STATE_CONFLICT` + `failed_precondition`，消息指明已存在的栈或工单。终态且无栈的历史工单不拦。
- **备选**：允许同路径多次申请——后一次会静默覆盖前一次的代码和 state；引入"实例名"维度区分多实例——属于抽象调整，放到 MVP 之后评估。

### D48 — 资源清单在 reconciling 阶段采集
- **决策**：apply 成功后，在 reconciling 阶段由 `PlanApplyRunner` 的新方法 `CollectInventory` 执行 `terraform output -json` 与 `terraform state pull`。它复用 `buildEnv` 的凭据注入和 `Adapter` 接口，解析逻辑是两个纯函数（`ParseTerraformOutputs`、`ParseTerraformState`）。结果写入对应 `stacks` 行并记录最近一次工单。采集失败只写一条事件，不改变工单结果。
- **备选**：直接解析 MinIO 里的 state 对象——需要后端凭据并绕过 terraform 的锁语义；从 apply 日志里正则提取——不可靠。

### D49 — 入库前脱敏
- **决策**：输出按 Terraform 标记的 `sensitive` 打码为固定占位；资源属性只保留标识类白名单键（`id`、`name`、`*_id`、`cidr_block`、`status`、`instance_type`、`availability_zone`、`image_id`、`region` 等），其余一律丢弃。这是 D30"state 敏感字段保护"在清单上的体现。
- **理由**：资源清单存在元数据库里，任何密钥都不应该出现在那里。

### D50 — 契约只做字段追加
- **决策**：`Stack` 消息追加 `outputs`（`repeated StackOutput`）、`resources`（`repeated StackResource`）、`last_request_id`。不新增 RPC。数据随 `LifecycleService.ListStacks`（Server 层）一次返回。
- **备选**：新增 `GetStack` / `ListStackResources` RPC——多出请求和权限面，清单页一次取够即可。

### 错误语义（沿用 D 系列既有原则，不新开编号）
- core 层保留 sentinel 链（`%w`），handler 用 `errors.Is` 识别后映射。
- 参数解析失败、校验失败 → `SCHEMA_INVALID` + `invalid_argument`；重复版本 → 已存在语义；重复申请 → `STATE_CONFLICT` + `failed_precondition`。
- 返回客户端的消息经 `orchestrator.ScrubPaths` 脱敏；服务端日志保留原文。

## 04-涉及的模块

- `server/core/registry`：注册路径校验、sentinel。
- `server/api/connect/registry.go`：错误映射抽成纯函数。
- `server/api/connect/lifecycle.go`：`shouldReplayRequest`、重复申请判定、`clientMessage` 抽成纯函数并由 handler 调用。handler 层业务逻辑的完整下沉不在本 change，这里只抽出可测的 seam。
- `server/core/catalog`：`missingRequiredFields`（黄金表单必填校验）。
- `server/core/terramate`：`CollectInventory` 与两个解析纯函数。
- `server/core/orchestrator`：reconciling 阶段调用采集；导出 `ScrubPaths`。
- `server/data/repo`：`stacks` 增列与更新方法；重复判定查询。
- `contracts/platform/v1/lifecycle/dto.proto`：追加字段；`buf generate` 重出 Go / TS。
- `web/src`：资源清单详情抽屉；版本字段；`statusToKey` 单一映射。

## 05-迁移与回滚

- 新增 goose 迁移：`stacks` 追加 `outputs_json`（默认 `{}`）、`resources_json`（默认 `[]`）、`inventory_captured_at`、`last_request_id`（可空）；down 删列。
- 代码回滚后新增列闲置，无害。
- 既有栈的新增列为空，界面显示"暂无（部署于旧版本）"；下一次 apply 后补齐。

## 06-测试策略

- 纯函数单测，表驱动：`go test ./core/registry/... ./core/orchestrator/... ./core/terramate/... ./core/catalog/... ./api/connect/...`。
- 数据库测试（testcontainers，CI 执行；无 Docker 的开发机显式 `t.Skip`）：`go test ./data/repo/...`。
- 前端逻辑：`npm test`（vitest）。界面改动在行为可用后用浏览器核对，不先写端到端测试。
- 真实云一对一验证：五个模块各走一遍全链；零上下文 agent 按手册逐项走查。
- 收口：`make build`、`make test`、`make lint`。

## 07-风险与开放问题

- [采集延长 reconciling 时长] → 两个命令各设超时；失败不阻塞结果。
- [敏感信息入库] → D49 脱敏；测试覆盖 sensitive 输出与 `password`、`private_key` 属性被丢弃。
- [重复拦截误伤] → 只拦"已有栈"与"进行中工单"；失败、取消、拒绝的不拦；幂等重放优先。
- [ECS 可购规格取决于云账号授权] → 验证阶段实测；若账号确实无购买权限，记录为外部限制并在手册注明。
- 开放问题：同目标多实例应该用基数配置还是实例名表达——MVP 之后的抽象评估里定。
