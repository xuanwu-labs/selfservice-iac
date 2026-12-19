## 01-背景与现状

平台有四个事实源：元数据库（申请、审批、授权）、Git 钉住的 commit（代码）、Terraform state（资源）、云账单（成本）。工单在 `server/core/orchestrator` 的 Pipeline 里推进，apply 成功后进入 reconciling 阶段，目前这一阶段只做两件事：往 `stacks` 表写一行指针（`server/data/repo/lifecycle.go` 的 `RecordStack`），把生成代码推到执行仓库。

由此产生的现状：
- `stacks` 行只有组件、环境、团队、路径、commit，没有输出值和资源清单。资源清单页只能显示一行标签，提案承诺的"回写资源信息"没有落地。
- 模块注册时声明的依赖不经校验直接入库；补声明接口却接了校验。同一个规则两个入口只堵了一个。
- 同团队、同环境、同目录项可以反复申请，栈路径相同，后一次会覆盖前一次。
- 对 W19–W32 的两轴评审共 34 条属实发现（主提案 `assess/code-review-w19-w32-20261218.md`）。
- 真实云上只验证了 VPC、VSwitch、安全组；ECS 九次申请全部在 apply 阶段失败，nat-gateway 从未申请。
- 模块契约里标了 `sensitive = true` 的变量（如 ECS 的 `password`）没有按主设计处理：用户填写的值被原样写进生成的 HCL，明文存在工单的 `form_values_json` 与 `resolved_params_json` 里，并随 `ListRequests` 返回。执行仓库的 main 里目前没有明文，只因为 ECS 的 apply 一直没成功——生成代码到 reconciling 阶段才推送。主设计 docs/06 §5.2 的占位符契约是针对 provider 块写的（环境变量优先于字面值），对模块参数不成立，一直没有可执行的方案。
- `CreateRequest` 不校验输入键是否在表单 schema 内：表单没暴露的字段（包括敏感字段和 `create`、`deletion_protection` 这类开关）可以直接经接口写入。

约束：不改 Terramate；proto 只做向后兼容的追加；按设计属 Phase 2 的能力（OIDC、RBAC、容器执行器、审批 DSL、异步执行）不在本 change。

## 02-目标与非目标

**目标**（验收清单，与主提案 §43 一致）：
- M1 五个已注册模块各自在真实云上走通 申请 → 审批 → apply → 销毁。
- M2 申请表单只让用户决定必须由用户决定的字段；上游依赖从已部署资源中选择（W11 已实现，本次只验证）。
- M3 申请后能看进度、看结果、看资源（输出值、资源清单、关联工单与 commit）。
- M4 手册每个功能点一对一验证通过。
- M5 两轴评审的属实发现全部修复，且修复带测试。
- M6 用户填写的敏感值不出现在 Git、接口响应和日志里，落库为密文；执行期由平台注入。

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
- **决策**：`Stack` 消息追加 `outputs`（`repeated StackOutput`）、`resources`（`repeated StackResource`）、`last_request_id`、`inventory_captured_at`（界面据此区分"暂无"与"已采集"）。不新增 RPC。数据随 `LifecycleService.ListStacks`（Server 层）一次返回。既有字段 `created_at` / `updated_at` 此前 `ListStacks` 没有填，本次一并填上，资源清单的"部署于"列才有值。
- **备选**：新增 `GetStack` / `ListStackResources` RPC——多出请求和权限面，清单页一次取够即可。

### D51 — 敏感变量：Git 只留声明，运行期注入
- **决策**：以模块契约的 `sensitive` 标记为唯一判据，贯穿四处。
  1. **落库**：`CreateRequest` 对敏感变量的输入值先密封再写入 `form_values_json`。密封值是带版本前缀的字符串 `secbox:v1:<base64>`，由 `core/secrets` 的 `Box` 用平台主密钥（`AETHER_SECRET_KEY`，与云凭据同一把）做 AES-GCM，附加认证数据绑定变量名。幂等用的 `form_hash` 仍按明文计算，幂等语义不变。
  2. **生成**：codegen 对敏感变量不写字面值。模块参数写成 `password = var.password`，并在栈的根模块生成 `variable "password" { type = string, sensitive = true }`。根变量声明只带得出契约里的空串默认值（`default = ""`，未填写时 terraform 取模块自己的默认值）；契约默认值非空的敏感变量，codegen 拒绝生成——非空默认值等于把密钥写进了模块仓库。（不用 `default = null`：本地 terraform 实测，null 参数不会回退到模块默认值。）是否提供过值不影响生成结果，确定性不变。`resolved_params_json` 的溯源快照里，敏感变量的值写固定占位 `<secret>`。
  3. **执行**：`ResolvePlanCtx` 解封本工单的敏感值放进 `PlanCtx.SecretVars`，`PlanApplyRunner` 以 `TF_VAR_<name>` 注入子进程环境。plan、apply、destroy 三条路径共用 `buildEnv`，只实现一处。`PlanCtx` 不进日志，不进错误消息。
  4. **接口**：`GetRequest`、`ListRequests` 返回的表单值里，敏感变量一律为空串，界面显示"已隐藏"。
- **理由**：`TF_VAR_` 是 Terraform 的原生机制，Git 里的代码可以直接 `terraform plan`；密文内嵌在工单里，不需要改表结构。
- **备选**：按主设计 docs/06 §5.2 把 `__TM_SECRET_<NAME>__` 写进 HCL、执行前由执行器替换——执行前改写工作区文件会让工作区与 Git 不一致。把敏感值存进 `credentials` 表——要改表的 kind 约束和轮换语义，收益只是复用一张表。
- **不做**：map 基数下按实例区分的敏感字段（codegen 遇到即报错；MVP 没有这种目录项）；敏感变量同时被上游依赖注入绑定（codegen 会去掉该依赖绑定，plan 阶段报缺值，不会静默用错值；MVP 没有这种目录项，语义 Phase 2 再定）；敏感值的轮换，以及引用已有凭据而不是填写明文（Phase 2）。

### D52 — 表单输入允许清单
- **决策**：`CreateRequest` 只接受表单 schema（`form_schema_json`）里声明的键，以及平台自己合并的 `__upstream_*` 键；其余键返回 `SCHEMA_INVALID` + `invalid_argument`，消息列出多余的字段。规则是 `server/core/catalog` 里的纯函数，与必填校验 `MissingRequiredFields` 并列。表单 schema 解析失败时跳过这项校验并记日志，与必填校验的既有行为一致。
- **理由**：表单裁剪的治理含义是"只暴露少数字段，其余走默认值"。后端没有允许清单时，调用方经接口就能写入未暴露的变量，绕过治理。
- **备选**：只拒绝敏感键——开关类的隐藏字段同样不该被绕过，且规则会随敏感标记的准确性变化。

### D53 — 表单必填只认 schema 的 required
- **决策**：`CreateRequest` 的必填校验只看表单 schema 的 `required` 数组，与前端一致。`required` 在发布目录项时由 `GenerateFormSchema` 按模块契约生成（没有默认值的变量）。不再从"空串默认值"推断必填，也不再依赖描述里的"留空 / 为空"字样。
- **理由**：W29 加的服务端校验把所有没有可用默认值的字段都当成必填，只靠描述里的关键词豁免。真实链路上它要求 ECS 申请必须填写 `key_name`、`kms_encrypted_password` 等九个可选字段，交换机申请必须填写描述；而前端只认 `required`，前后端不一致。模块里"默认空串 + validation"的写法（如 `vpc_cidr`）让契约看不出语义上的必填，这是模块侧的问题：在模块仓库里改成地道的写法（必填变量不声明默认值）后重新注册即可，平台不为此猜。
- **备选**：保留推断、给模块描述补关键词——规则继续依赖文案；提取器解析 validation 块来推断——要改契约并重新注册所有模块。

### 错误语义（沿用 D 系列既有原则，不新开编号）
- core 层保留 sentinel 链（`%w`），handler 用 `errors.Is` 识别后映射。
- 参数解析失败、校验失败 → `SCHEMA_INVALID` + `invalid_argument`；重复版本 → 已存在语义；重复申请 → `STATE_CONFLICT` + `failed_precondition`。
- 返回客户端的消息在 `WrapInterceptor` 出口统一经 `errors.ScrubPaths`（`server/internal/errors`，时间线事件共用同一实现）脱敏；服务端日志保留原文。

## 04-涉及的模块

- `server/core/registry`：注册路径校验、sentinel。
- `server/api/connect/registry.go`：错误映射抽成纯函数。
- `server/api/connect/lifecycle.go`：`shouldReplayRequest`、重复申请判定、`clientMessage` 抽成纯函数并由 handler 调用。handler 层业务逻辑的完整下沉不在本 change，这里只抽出可测的 seam。
- `server/core/catalog`：`missingRequiredFields`（只认 schema 的 `required`）；表单输入允许清单。
- `server/core/secrets`：`Box`（密封 / 解封工单里的敏感值）。
- `server/core/codegen`：敏感变量转接为根变量；溯源快照里写占位。
- `server/core/terramate`：`CollectInventory` 与两个解析纯函数；`TF_VAR_` 注入。
- `server/core/orchestrator`：reconciling 阶段调用采集；`ResolvePlanCtx` 解封敏感值；`ScrubPaths` 归属 `server/internal/errors`（不再由 orchestrator 导出）。
- `server/data/repo`：`stacks` 增列与更新方法；重复判定查询。
- `contracts/platform/v1/lifecycle/dto.proto`：追加字段；`buf generate` 重出 Go / TS。
- `web/src`：资源清单详情抽屉；版本字段；`statusToKey` 单一映射。

## 05-迁移与回滚

- 新增 goose 迁移：`stacks` 追加 `outputs_json`、`resources_json`、`inventory_captured_at`、`last_request_id`，四列均可空、无默认值，接口把 NULL 当作"未采集"；down 删列。
- 代码回滚后新增列闲置，无害。
- 既有栈的新增列为空，界面显示"暂无（部署于旧版本）"；下一次 apply 后补齐。
- 新增 goose 迁移清洗存量：已有工单的 `form_values_json` 与 `resolved_params_json` 里，属于敏感变量的明文值替换为占位 `<scrubbed>`，按各自模块契约的 `sensitive` 标记判定。这些工单的敏感值不可恢复，重试时需重新申请。开发库里受影响的只有 9 条失败的 ECS 测试工单。
- 开发机上遗留的请求工作树（`server/tmp/workspaces/default/req-*`）里的旧 `main.tf` 可能含明文。复核结果（2026-12-19）：现存 8 个工作树里的 `password` 均为空串；本地执行仓库（39 个提交）与 Gitea 远端（36 个提交）的全部历史里没有非空的 `password` 字面值，也没有云凭据。明文只存在于元数据库，由上面的迁移处理。

## 06-测试策略

- 纯函数单测，表驱动：`go test ./core/registry/... ./core/orchestrator/... ./core/terramate/... ./core/catalog/... ./api/connect/...`。
- 数据库测试（testcontainers，CI 执行；无 Docker 的开发机显式 `t.Skip`）：`go test ./data/repo/...`。
- 前端逻辑：`npm test`（vitest）。界面改动在行为可用后用浏览器核对，不先写端到端测试。
- 真实云一对一验证：五个模块各走一遍全链；零上下文 agent 按手册逐项走查。
- 敏感值不落明文：对生成物（golden 文件）、溯源快照、proto 映射、runner 的环境变量分别断言。真实云上带密码申请一次 ECS 成功后，核对执行仓库、元数据库、接口响应均无明文。
- 收口：`make build`、`make test`、`make lint`。

## 07-风险与开放问题

- [采集延长 reconciling 时长] → 两个命令各设超时；失败不阻塞结果。
- [敏感信息入库] → D49 脱敏；测试覆盖 sensitive 输出与 `password`、`private_key` 属性被丢弃。
- [存量清洗不可逆] → 只改敏感键；迁移前先按同样条件计数核对。开发库实际清洗 6 条失败的 ECS 测试工单（迁移 025 已执行）。迁移的第一版把契约对象当数组遍历，会静默一行都不清洗；已改为读取 `variables` 键并在真实数据副本上验证，另有数据库回归测试。
- [敏感值经环境变量进入子进程] → 与云凭据走同一条 `buildEnv` 路径，子进程结束即消失；`PlanCtx` 的格式化输出不包含 `SecretVars`。Terraform 对 `sensitive` 变量的值在 plan / apply 输出里打码。
- [`wire_gen.go` 手工维护] → 已解除（任务 5.3a）。此前 wire 无法生成，文件自 W7-B 起手工维护，W17 销毁协作者、D48 清单采集、D51 密封盒（`secrets.NewBox` 与两处 `SetSecretBox`）是手工写入的，重新生成会静默丢掉。现在 wire 以固定版本钉在 `server/tools/`，`make wire-gen` 能真正生成；这几处装配连同 W5 凭据存储、D5 审计注册都写成装配根 `cmd/server/wire.go` 里的 provider 函数，生成物是 wire 的输出。
- [6.10 的真实云验证受同一账号阻断] → 平台侧已用一条带密码的 ECS 工单走完 plan 与 apply 两段：生成的 `main.tf` 只有 `var.password`，`form_values_json` 是密封值，溯源快照是 `<secret>`，`GetRequest` / `ListRequests` 返回空串，服务日志、事件表、执行仓库本地与 Gitea 全历史 0 处明文。apply 在云侧被 `InvalidAccountStatus.NotEnoughBalance` 拒绝，实例创建后的核对待账号恢复。
- [允许清单误伤既有调用方] → 只拦表单 schema 之外的键；前端提交的就是 schema 内的字段加 `__upstream_*`，不受影响。
- [模块用"默认空串 + validation"表达必填] → 修正模块写法之前，这类字段不会被提前拦截；提交后由 terraform 在 plan 阶段报出校验错误，损失约 20 秒和一次失败工单。
- [重复拦截误伤] → 只拦"已有栈"与"进行中工单"；失败、取消、拒绝的不拦；幂等重放优先。
- [ECS 与 NAT 的真实云验证受云账号计费状态阻断] → 实测：VPC、vSwitch、安全组三个模块的全链路（申请 → 审批 → apply → 清单可见 → 销毁）已通过，销毁后云上资源与资源清单均为零残留。ECS 与 NAT 网关卡在账号计费状态：申请 ECS 返回 `InvalidAccountStatus.NotEnoughBalance`，NAT 返回 `OperationFailed.UnpaidBillsExist`，只有账号所有者能处理。阿里云 CLI 实测（2026-12-19，只读接口）：账号可用余额为 -2.23 元，这是根因（现金 0、信用额度 0）。CLI 另核实：目录项原默认镜像 ID 在阿里云查不到，换成的 `aliyun_3_x64_20G_alibase_20261206.vhd` 存在且可用；`ecs.hfc6.large` 在 cn-hangzhou-h 后付费可购，原默认 `ecs.s6.large` 在该可用区不可购；区域内 0 台实例、0 个安全组、0 个 NAT，3 个 VPC 和 9 个交换机都不是平台建的。维护者 2026-12-19：因账号原因暂缓。维护者充值后复测（2026-12-19）：余额 17.77 元、无代金券与信用额度，申请 ECS 仍被同一错误码拒绝（工单 922095104343146496）。也就是说卡的门槛不是"余额不为负"：按量付费下单要求账户余额（含代金券）达到最低额度（阿里云文档写的是 100 元，原文页未能直接打开核对）。VPC、交换机、安全组三个上游曾通过平台建好并保留供查看，维护者看完后已销毁，云上与执行仓库零残留。维护者 2026-12-19 决定不充值：按量付费下单要求账户可用余额不低于 100 元，维护者决定不充值：ECS 与 nat-gateway 的真实云创建不再验证，视为创建流程整体验证完成；7.1b、6.10、7.2 因此保持未勾，是否带着这个结论归档由维护者定。
- [ECS 平台侧缺陷] → 已修三项并复测到计费拦截为止：目录项默认镜像 ID 不存在（`InvalidImageId.NotFound`）、默认规格在测试可用区无货、必填规则误拦可选字段（D53）。当时 `ecs.c6t.large` 报 `InvalidParameter.KmsNotEnabled`，曾据此写成"需开通 KMS"；阿里云 CLI 实测 KMS 可用（`ListKeys` 成功，1 个密钥），这个说法不成立，该报错的原因待账号恢复后核实，规格暂不作为默认。
- [含数据库的测试从未真正运行] → 迁移 013 的三条种子语句与带条件的唯一索引不匹配，任何空库都过不了 013；开发库没暴露，是因为它的 013 在文件被改动之前执行。已修，并补了"在空库上应用整条迁移链"的回归测试。本 change 的 4 个数据库用例写的时候没有可用 Docker，修好 013 后才第一次运行，暴露出造数缺字段、没初始化 id 生成器、没造工单行等问题，均已修到通过。合并门槛是短测试，不受此事影响。
- [交换机不选可用区会在 apply 阶段失败] → 零上下文走查发现：模块把 `zone_id` 声明成默认空串，表单不标必填；plan 不调用云接口所以通过，审批之后 apply 才被阿里云拒绝（`MissingParameter: ZoneId`），还因为时间线不显示原因（已修）而无从排查。开发库的交换机目录项已补可用区默认值；根治要在模块仓库把 `zone_id` 改成没有默认值的必填变量，并入下面的模块仓库建议。
- [旧的数据库测试从未运行] → 迁移 013 修好之后，11 个本分支未触碰的旧用例第一次运行并失败，维护者指示一并修。多数是造数过时；其中三处是产品缺陷，均已修：保存 State 后端时省略的 `access_style` 没有落到默认值（校验函数的注释说默认 oidc，但没有代码实现）；销毁接口的下游依赖拦截排在了"本节点未配置销毁"和确认组件名之后，与手册不符，现在紧跟在加载资源栈之后；`ModuleRepo.ListByDynamicFilter` 的查询缺 `module_path` 列。含数据库的全量测试现在 35 个包全部通过。
- [测试容器在远程主机上堆积] → 共享的测试库容器没有任何地方终止它：没有 `TestMain` 的测试二进制没有退出钩子，远程 Docker 又禁用了 ryuk。一轮全量测试留下 42 个运行中的容器。容器现在启动 15 分钟后自行退出并删除，已停止的会被重建。`server/AGENTS.md` 里"容器名带 `testdb_` 前缀"的说法不成立，已更正。
- [内网地址与开发库口令入库] → `server/AGENTS.md`、`server/config.yaml`、`server/.env.example` 三个受控文件里有真实值，违反 `rules.git`。已改为占位符；开发库地址与口令改由 `AETHER_DATA_DATABASE_HOST` 与 `AETHER_DATA_DATABASE_PASSWORD` 提供，缺省时工具报错退出。口令仍留在 git 历史里，但已于 2026-12-19 轮换，旧值被数据库拒绝，失效；两份历史评估记录里的 3 处地址也已按维护者决定换成占位符。注意容器环境变量里的旧值不会影响登录（只在首次初始化数据目录时使用）；若清空数据目录重建容器，启动参数里的口令要和 `server/.env` 对上。
- [`wire_gen.go` 的手工装配没有守护] → linter 跳过生成物。`cmd/server/wire_gen_guard_test.go` 守护两半：`wire.go` 里必须保留各处 setter 与 `Register` 的调用，生成物的注入函数必须调用对应的 provider。后半只看注入函数里的调用：wire 会把 `wire.go` 的全部声明原样拷进生成物，只按名字找的话，注入函数不再调用某个 provider 也发现不了（第四轮两轴评审发现，已修）；有一个用例专门把注入函数改成手写内联，断言守护必须报出来。
- [apply 只执行已审批的内容] → 此前已审批的 plan 缺失或过期时，会重新 plan 并自动执行，违反 D21。现在缺失即拒绝；过期时重新生成一份，与已审批的变更逐项比较，一致才执行，时间线留一条说明，不一致按可重试失败处理。新建资源首次部署是否会过期取决于环境（真实云验证两遍均未过期），所以保留带核对的兜底而不是一律拒绝。
- [销毁前的下游依赖检查] → 检查询出错时此前记一条日志后放行，现在拒绝销毁，稍后重试即可。
- [权限校验未启用] → 属本 change 的"不做"项。`server/AGENTS.md` 与操作手册已如实写明：管理类接口没有角色校验，服务只能部署在可信网络内。权限模型的细化见主提案 `docs/05a-权限模型细化.md`。
- [工单主业务没有按领域组织] → DDD 评估（`docs/01-DDD一致性评估.md`）的结论：分层骨架与纯逻辑部分符合设计，工单的受理、审批、执行、销毁散在接口层、数据层与编排包三处。结构调整不在本 change，另行立项。
- 维护者 2026-12-19：6.10、7.1b、7.2 因云账号原因暂缓。
- 开放问题：已发布的目录项没有更新或下线的接口（`PublishCatalogItem` 只做插入，`UpdateCatalogItem` 查询已生成但未接入），修正默认值目前只能直接改库。MVP 之后补目录项生命周期。
- 开放问题：模块仓库建议同步修改（尚未动）——镜像 ID 改为数据源查询、默认规格换成可购的、必填改为惯用写法（不带默认值）、规格校验正则放宽连字符。推送远端需维护者确认。
- 开放问题：同目标多实例应该用基数配置还是实例名表达——MVP 之后的抽象评估里定。
