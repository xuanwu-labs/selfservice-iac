## Why

MVP 主链路（申请 → 代码生成 → plan → 审批 → apply → 销毁）目前只在 VPC、VSwitch、安全组三种模块上跑通。对 W19–W32 的两轴代码评审（主提案 `assess/code-review-w19-w32-20261218.md`）查出 34 条属实发现，其中注册路径的依赖声明绕过治理校验、同版本重复注册返回 500、同步接口的错误未脱敏等直接影响正确性。同时主提案承诺的"回写资源信息"没有落地：资源清单只能显示一行标签，用户申请完看不到自己拿到了什么。核实 ECS 失败原因时还发现：模块契约标了 `sensitive` 的变量没有按主设计保护，用户填写的密码被原样写进生成的 HCL 和工单数据，并随接口返回；只是因为 ECS 一直没申请成功，明文才没有进执行仓库。维护者要求先把最小 MVP 修完并完成一对一全链路验证，再评估抽象调整与前端重设计。

## What Changes

- **模块注册**：注册时声明的依赖接入治理校验（自引用、未知变量、未注册的上游、不存在的输出键一律拒绝，不落库）；同版本重复注册返回"已存在"语义；参数与校验错误使用 SCHEMA_INVALID 业务码。
- **申请生命周期**：同团队、同环境、同目录项已有资源栈或进行中工单时拒绝重复申请（幂等重放优先放行）；同步接口返回给客户端的错误消息做本机路径脱敏，服务端日志保留原文。
- **资源可见性**：apply 成功后在 reconciling 阶段采集 Terraform 输出与资源清单（脱敏后）并入库；`ListStacks` 返回这些数据；资源清单增加详情抽屉。
- **敏感输入保护**：模块契约标了 `sensitive` 的变量，用户填写的值密封后落库；生成的 HCL 只留 `var.<name>` 转接和 `sensitive` 根变量声明，真值在执行期以 `TF_VAR_<name>` 注入；溯源快照与接口响应不回显。`CreateRequest` 只接受表单 schema 内的输入键。存量工单里的敏感明文清洗为占位。
- **前端缺陷**：注册表单版本字段恢复可手动输入；Git 源拉取防抖；前端源码去除内网 IP。
- **工程卫生**：契约注释变更后重跑生成；`NewEntitlementHandler` 进 ProviderSet；为没有测试的修复补测试；新增的纯函数测试改为表驱动。
- **模块库与验证**：定位并修正 ECS 申请在真实云上 apply 失败的原因；打通 nat-gateway；五个已注册模块在真实云上逐一走通 申请 → 审批 → apply → 清单可见 → 销毁；手册每个功能点一对一验证；手册对齐新行为。
- **不做**（按设计属 Phase 2）：OIDC 与 RBAC、容器化执行器、审批 DSL、异步执行。抽象与接口隔离的调整、前端重设计在 MVP 之后另行立项。

## Capabilities

### New Capabilities

（无。）

### Modified Capabilities

- `module-registry`：注册流程增加依赖声明校验；重复版本与参数错误的错误语义。
- `request-orchestration`：reconciling 阶段采集并保存资源清单；新增重复申请防护；敏感值在执行期经 `TF_VAR_` 注入。
- `code-generation`：敏感变量不写字面值，转接为 `sensitive` 根变量；溯源快照不回显。
- `lifecycle-api`：`ListStacks` 返回输出与资源清单；返回客户端的错误消息脱敏；`CreateRequest` 的重复申请拦截、输入允许清单与敏感值密封；接口不回显敏感值。
- `web-frontend`：资源清单详情抽屉；注册表单版本字段可手动输入；敏感字段不显示明文。

## Impact

- **影响层级**：平台层（server / web / contracts）。不涉及 CLI、LSP、HCL、config、stack、generate、cloud 层；不改动 Terramate 的任何行为。
- **代码**：`server/core/registry`、`server/core/orchestrator`、`server/core/terramate`、`server/core/catalog`、`server/core/codegen`、`server/core/secrets`、`server/api/connect`、`server/data/repo`、两条 goose 迁移（`stacks` 增列、存量敏感值清洗）、`contracts/platform/v1/lifecycle/dto.proto`（仅追加字段）、`web/src`。
- **接口**：proto 只做向后兼容的字段追加（`Stack` 增加输出、资源清单、最近一次工单）；不增删 RPC。`CreateRequest` 新增一条校验：表单 schema 之外的输入键被拒绝。
- **兼容性**：不破坏已有 Terramate 配置或 CLI 用法。既有 stacks 行的新增列为空值，界面显示"暂无（部署于旧版本）"。含敏感变量的栈，生成代码的形态发生变化（参数由字面值变为 `var.<name>`），只影响新生成的工单。
- **数据库**：`stacks` 表追加 `outputs_json`、`resources_json`、`inventory_captured_at`、`last_request_id`，全部可空或带默认值，迁移可回滚。`requests` 表结构不变；敏感值以 `secbox:v1:` 前缀的密封字符串存放，存量明文由迁移替换为占位。不涉及 HCL 语法或 config schema。
- **风险**：采集发生在 apply 之后，采集失败不得改变工单结果（只记事件）；资源属性只保留白名单字段、敏感输出打码，避免把密钥写入数据库。敏感值经环境变量传给 terraform 子进程，`PlanCtx` 不得进入日志。
- **外部系统**：真实云验证会在阿里云测试账号创建并销毁 ECS、NAT 网关等按量计费资源，每次验证后清零。
