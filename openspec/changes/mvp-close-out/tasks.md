## 01-模块注册缺陷清零

- [x] 1.1 实现：注册路径在持久化依赖之前调用 `registry.ValidateDependencyDeclarations`，失败返回 sentinel（`registry.ErrInvalidDependencyDeclarations`，`%w` 包装）；单条依赖落库失败记日志（`server/core/registry/service.go`）
- [x] 1.2 测试：`go test ./core/registry/...` —— 自引用、未知变量、不存在的输出键被拒且不落库；合法声明正常落库
- [x] 1.3 实现：同版本重复注册保留 sentinel 链并映射为"已存在"语义；registry handler 的参数 / 校验错误改用 SCHEMA_INVALID（`server/api/connect/registry.go`）
- [x] 1.4 测试：错误映射纯函数的表驱动用例（`go test ./api/connect/...`）
- [x] 1.5 实现：`DeprecateModule` 不再吞掉加载依赖的错误；Go 注释去中文；`suggest_test.go`、`validate_deps_test.go` 改为表驱动 + `t.Run` + testify
- [x] 1.6 测试：`go test ./core/registry/... ./api/connect/...`

## 02-申请生命周期缺陷清零

- [ ] 2.1 实现：返回客户端的错误消息统一经 `clientMessage`（格式化 + `orchestrator.ScrubPaths`），覆盖 plan 与 destroy 的失败路径；服务端日志保留原文（`server/api/connect/lifecycle.go`、`server/core/orchestrator/events.go`）
- [ ] 2.2 测试：`clientMessage` 与 `ScrubPaths` 的表驱动用例（含带空格的路径、尾冒号路径）
- [ ] 2.3 实现：修复 `events.go`、`scrub_test.go` 注释里的回车字节；恢复 `lifecycle.go` 与 `web/src/api.ts` 两处被截断的文档注释
- [ ] 2.4 补测试：`Pipeline.Retry`、`shouldReplayRequest`、`missingRequiredFields`（`server/core/catalog`）、`statusToKey`（`go test ./core/orchestrator/... ./api/connect/... ./core/catalog/...`；`npm test`）

## 03-重复申请防护

- [ ] 3.1 实现：`CreateRequest` 在幂等重放之后、落库之前检查同（目录项、环境、团队）的资源栈与非终态工单，命中返回 STATE_CONFLICT + failed_precondition（`server/api/connect/lifecycle.go`、`server/data/repo`）
- [ ] 3.2 测试：判定纯函数的表驱动用例；仓储查询的数据库测试（CI 执行，无 Docker 时 `t.Skip`）

## 04-资源可见性

- [ ] 4.1 迁移：`stacks` 追加 `outputs_json`、`resources_json`、`inventory_captured_at`、`last_request_id`（可空或带默认，可回滚）
- [ ] 4.2 实现：`terramate.ParseTerraformOutputs`、`ParseTerraformState` 纯函数（输出打码、属性白名单）与 `PlanApplyRunner.CollectInventory`（`server/core/terramate`）
- [ ] 4.3 测试：解析纯函数的表驱动用例（含 sensitive 输出、`password` 与 `private_key` 属性被丢弃）；`CollectInventory` 用 fake Adapter（`go test ./core/terramate/...`）
- [ ] 4.4 实现：reconciling 阶段调用采集并写入 stacks，记录最近工单；失败记事件、不改变结果（`server/core/orchestrator`、`server/data/repo`）
- [ ] 4.5 测试：`go test ./core/orchestrator/...`（fake runner + fake recorder，覆盖成功与失败两条路径）；`go test ./data/repo/...`
- [ ] 4.6 实现：`Stack` 追加 `outputs`、`resources`、`last_request_id` 并 `buf generate`；`ListStacks`、`ListUpstreamStacks` 填充新字段
- [ ] 4.7 实现：资源清单详情抽屉（输出值、资源清单、最近工单、commit；未采集时显示"暂无"）
- [ ] 4.8 测试：清单展示纯函数的 vitest 用例；界面核对与接口数据一致

## 05-工程卫生与前端缺陷

- [x] 5.1 实现：注册表单版本字段恢复可手动输入（`normalizeVersionRef` 去掉装饰前缀）；Git 源拉取加 300ms 防抖（`web/src/pages/ModulesPage.tsx`）
- [x] 5.2 测试：`normalizeVersionRef` 的 vitest 用例；`npx tsc --noEmit -p .`
- [x] 5.3 实现：契约注释变更后 `buf generate`（远端插件已钉版本）；`NewEntitlementHandler` 进 ProviderSet；前端源码去除内网 IP
- [ ] 5.3a 待维护者确认：`make wire-gen` 仍无法运行。`wire_gen.go` 自 W7-B 起为手写维护；解除 `workspace.NewManager` 的 string 参数歧义后，wire 仍缺 15 个绑定（凭据仓储与 11 个 orchestrator 接口等）。属独立的依赖注入重构，建议移出本 change 另行立项
- [x] 5.4 核对：生成物与契约一致（旧注释 0 处）；`go build ./...` 通过；`grep -rn '192\.168\.' web/src` 为 0 条
- [x] 5.5 文档：change 内的契约文档对齐裁剪后的 RPC 清单（主线 specs 的同步由维护者发起 `/opsx:sync`）

## 06-模块库与全链路一对一验证

- [ ] 6.1 实现：修正 ECS 模块 `instance_type` 校验与可用的规格 / 镜像默认值；打通 nat-gateway 链路
- [ ] 6.2 验证：五个模块 ×（申请 → 审批 → apply → 清单可见 → 销毁）在真实云上逐一通过，测试后零残留
- [ ] 6.3 验证：管理设置每个功能点一对一（零上下文 agent + 手册，逐项记录）
- [ ] 6.4 文档：操作手册对齐新行为（重复申请拦截、资源清单详情、版本手动输入）

## 07-收口

- [ ] 7.1 两轴 code-review（规范轴 / 规格轴），修复属实发现
- [ ] 7.2 前端内嵌产物重建并提交；运行 `make build` 与 `make test`（含 `make lint`）做整体验证
