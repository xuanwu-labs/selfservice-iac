## 01-模块注册缺陷清零

- [x] 1.1 实现：注册路径在持久化依赖之前调用 `registry.ValidateDependencyDeclarations`，失败返回 sentinel（`registry.ErrInvalidDependencyDeclarations`，`%w` 包装）；单条依赖落库失败记日志（`server/core/registry/service.go`）
- [x] 1.2 测试：`go test ./core/registry/...` —— 自引用、未知变量、不存在的输出键被拒且不落库；合法声明正常落库
- [x] 1.3 实现：同版本重复注册保留 sentinel 链并映射为"已存在"语义；registry handler 的参数 / 校验错误改用 SCHEMA_INVALID（`server/api/connect/registry.go`）
- [x] 1.4 测试：错误映射纯函数的表驱动用例（`go test ./api/connect/...`）
- [x] 1.5 实现：`DeprecateModule` 不再吞掉加载依赖的错误；Go 注释去中文；`suggest_test.go`、`validate_deps_test.go` 改为表驱动 + `t.Run` + testify
- [x] 1.6 测试：`go test ./core/registry/... ./api/connect/...`
- [x] 1.7 实现：`GetModule` / `DeprecateModule` 的 ID 解析错误改用 SCHEMA_INVALID（两轴评审发现；测试与实现同一提交）

## 02-申请生命周期缺陷清零

- [x] 2.1 实现：返回客户端的错误消息统一经 `clientMessage`（格式化 + 脱敏）覆盖 plan 与 destroy 的失败路径，并在 `WrapInterceptor` 出口统一经 `errors.ScrubPaths`（`server/internal/errors`）脱敏兜底；服务端日志保留原文（`server/api/connect/lifecycle.go`、`server/core/orchestrator/events.go`）
- [x] 2.2 测试：`clientMessage` 与 `ScrubPaths` 的表驱动用例（含带空格的路径、尾冒号路径）
- [x] 2.3 实现：修复 `events.go`、`scrub_test.go` 注释里的回车字节；恢复 `lifecycle.go` 与 `web/src/api.ts` 两处被截断的文档注释
- [x] 2.4 补测试：`Pipeline.Retry`、`shouldReplayRequest`、`missingRequiredFields`（`server/core/catalog`）、`statusToKey`（`go test ./core/orchestrator/... ./api/connect/... ./core/catalog/...`；`npm test`）
- [x] 2.5 实现：`CreateRequest` 的必填校验只认表单 schema 的 `required`（与前端一致），去掉"空串默认即必填"与描述关键词推断；真实链路上旧规则强制 ECS 申请填写 `key_name`、`kms_encrypted_password` 等九个可选字段（`server/core/catalog/required_fields.go`、`server/api/connect/lifecycle.go`；测试与实现同一提交）

## 03-重复申请防护

- [x] 3.1 实现：`CreateRequest` 在幂等重放之后、落库之前检查同（目录项、环境、租户、团队）的资源栈与非终态工单，命中返回 STATE_CONFLICT + failed_precondition（`server/api/connect/lifecycle.go`、`server/data/repo`）
- [x] 3.2 测试：判定纯函数的表驱动用例；仓储查询的数据库测试（CI 执行，无 Docker 时 `t.Skip`）

## 04-资源可见性

- [x] 4.1 迁移：`stacks` 追加 `outputs_json`、`resources_json`、`inventory_captured_at`、`last_request_id`（均可空、无默认值，可回滚）
- [x] 4.2 实现：`terramate.ParseTerraformOutputs`、`ParseTerraformState` 纯函数（输出打码、属性白名单）与 `PlanApplyRunner.CollectInventory`（`server/core/terramate`）
- [x] 4.3 测试：解析纯函数的表驱动用例（含 sensitive 输出、`password` 与 `private_key` 属性被丢弃）；`CollectInventory` 用 fake Adapter（`go test ./core/terramate/...`）
- [x] 4.4 实现：reconciling 阶段调用采集并写入 stacks，记录最近工单；失败记事件、不改变结果（`server/core/orchestrator`、`server/data/repo`）
- [x] 4.5 测试：`go test ./core/orchestrator/...`（fake runner + fake recorder，覆盖成功与失败两条路径）；`go test ./data/repo/...`（数据库用例在真实的空库上跑通：测试写好后第一次能跑时暴露出造数缺字段、没初始化 id 生成器、没造工单行三处问题，已修）
- [x] 4.6 实现：`Stack` 追加 `outputs`、`resources`、`last_request_id` 并 `buf generate`；`ListStacks`、`ListUpstreamStacks` 填充新字段
- [x] 4.7 实现：资源清单详情抽屉（输出值、资源清单、最近工单、commit；未采集时显示"暂无"）
- [x] 4.8 测试：清单展示纯函数的 vitest 用例；界面核对与接口数据一致（浏览器实测：抽屉里的采集时间、6 个输出值、2 条资源、最近工单、commit 与 `ListStacks` 返回逐项一致；核对中发现并修复了 4.9 的两处缺陷）
- [x] 4.9 实现：界面核对发现的两处缺陷——资源清单状态列恒为"未知"（前端把已归一的状态键又转换了一次）、"部署于"列恒为空（`ListStacks` 没填 `created_at` / `updated_at`，前端行映射也没带时间戳）
- [x] 4.10 测试：4.9 的复现用例——`TestApplyStackTimes`（`go test ./api/connect/`），vitest 的 `migrationStatusTag` 与 `toStackResource`（`npm test`）

## 05-工程卫生与前端缺陷

- [x] 5.1 实现：注册表单版本字段恢复可手动输入（`normalizeVersionRef` 去掉装饰前缀）；Git 源拉取加 300ms 防抖（`web/src/pages/ModulesPage.tsx`）
- [x] 5.2 测试：`normalizeVersionRef` 的 vitest 用例；`npx tsc --noEmit -p .`
- [x] 5.3 实现：契约注释变更后 `buf generate`（远端插件已钉版本）；`NewEntitlementHandler` 进 ProviderSet；前端源码去除内网 IP
- [x] 5.3a 实现：`make wire-gen` 能真正生成 `wire_gen.go`（维护者 2026-12-19 决定现在修）。根因有两层：wire v0.6.0 的命令在 Go 1.26 下编译不过（它依赖的旧版 `x/tools` 用了新编译器不接受的写法），且机器上没有这个命令；之后 wire 还报 `workspace.NewManager` 有两个同为 string 的参数分不清。做法：wire 以固定版本钉在 `server/tools/`（独立 Go 模块，与库里用的 v0.6.0 一致），`make wire-gen` 先构建再生成；wire 表达不了的装配（从配置取值的构造参数、三处 setter、事件总线上的审计注册）移到装配根 `cmd/server/wire.go` 的 provider 函数里，领域包的构造器签名一个没动；没有调用方的 `workspace.ProviderSet`、`events.ProviderSet` 删除。验证：重新生成逐字节一致、`wire check` 通过、生成的装配函数与手写版逐项等价、构建 / vet / 测试 / lint 全过、用新生成的装配起服务并在真实云上走通 VPC 的申请 → 审批 → 部署 → 清单 → 销毁
- [x] 5.4 核对：生成物与契约一致（旧注释 0 处）；`go build ./...` 通过；`grep -rn '192\.168\.' web/src` 为 0 条
- [x] 5.5 文档：change 内的契约文档对齐裁剪后的 RPC 清单（主线 specs 的同步由维护者发起 `/opsx:sync`）
- [x] 5.6 实现：迁移工具的 `-config` 参数解析修复，`make migrate-up` / `migrate-down` / `migrate-status` 可用（`server/cmd/migrate`）
- [x] 5.6b 测试：`TestSplitFlags`（`go test ./cmd/migrate/`）
- [x] 5.7 实现：状态后端模板改用 `endpoints` 映射，去除 Terraform 的弃用告警（`server/core/codegen/templates`）
- [x] 5.7b 测试：`TestGenerate_S3EndpointUsesEndpointsMap`（`go test ./core/codegen/...`）
- [x] 5.8 测试：`ProviderSet` 必须登记本包全部 handler 构造器（补 5.3 所在提交缺的复现测试；两轴评审发现）
- [x] 5.9 实现：迁移 013 的三条种子语句补上与带条件唯一索引匹配的 `WHERE deleted_at IS NULL`——此前任何空库都过不了 013，全仓的数据库测试因此从未真正运行过（开发库的 013 是在文件被改动前执行的，所以没暴露）
- [x] 5.9b 测试：`TestNew_FreshDatabaseIsMigratedAndSeeded`（空库上应用整条迁移链并核对种子；`go test ./pkg/db/`，需 Docker）
- [x] 5.10 实现：清理 golangci-lint 存量 50 条（合并门槛 `make lint` 全绿），其中两处是真实缺陷——`ListCloudAccounts` 与 `SaveTeamGrant` 里被变量遮蔽吞掉的查询错误
- [x] 5.10b 测试：两个 handler 的查询失败路径用例（连不可达的连接池；`go test ./api/connect/`）
- [x] 5.11 测试：修到本 change 的 4 个数据库用例在真实的空库上通过（密封落库、迁移 025 回归、清单持久化两个）——写的时候没有可用 Docker，修好了迁移 013 之后才第一次运行
- [x] 5.12 实现：工单详情的时间线显示事件附带的失败原因——此前只要事件带状态迁移就只留迁移文字，原因被丢弃，失败的工单在界面上看不出为什么（零上下文走查发现）
- [x] 5.12b 测试：`timelineRows` 的 vitest 用例（保留消息、按时间排序、去重、去除终端颜色码）
- [x] 5.13 文案：工单列表的「已完成」页签改为「已结束」——它把失败、拒绝、取消都算在内，原名让人以为都成功了
- [x] 5.14 文档：操作手册按走查意见修正——依赖服务地址的说法、State 凭据的入口、即时校验的样式、自审批的表现、重试需要重新审批、已过时的已知边界

## 06-敏感输入保护

- [x] 6.1 实现：`core/secrets` 的 `Box`（密封 / 解封，`secbox:v1:` 前缀，附加认证数据绑定变量名）；`CreateRequest` 对模块契约标记 `sensitive` 的输入值先密封再落库，`form_hash` 仍按明文计算（`server/core/secrets`、`server/api/connect/lifecycle.go`）
- [x] 6.2 测试：`Box` 往返、篡改密文或换变量名解封失败；落库值为密封格式且 `form_hash` 不变（落库部分是数据库端到端测试，CI 执行；本机的证据是真实工单的库内值为密封格式）
- [x] 6.3 实现：codegen 对敏感变量不写字面值——模块参数转接为 `var.<name>`，生成 `sensitive = true` 的根变量声明；按实例区分的敏感字段报错；契约默认值非空的敏感变量报错；溯源快照写 `<secret>`（`server/core/codegen`）
- [x] 6.4 测试：golden 文件断言生成物不含明文；溯源快照不含明文（`go test ./core/codegen/...`）
- [x] 6.5 实现：`ResolvePlanCtx` 解封本工单的敏感值放进 `PlanCtx.SecretVars`；`PlanApplyRunner` 以 `TF_VAR_<name>` 注入子进程环境，plan / apply / destroy 共用；`PlanCtx` 不进日志（`server/core/orchestrator`、`server/core/terramate`）
- [x] 6.6 测试：fake Adapter 断言环境含 `TF_VAR_password`；缺值时不注入；`PlanCtx` 的格式化输出不含明文
- [x] 6.7 实现：`CreateRequest` 输入允许清单（表单 schema 之外的键拒绝，`SCHEMA_INVALID`）；`GetRequest` / `ListRequests` 对敏感值返回空串（含被迁移清洗成 `<scrubbed>` 的存量值）；工单详情对密码控件字段显示"已隐藏"（`server/core/catalog`、`server/api/connect/lifecycle.go`、`web/src`）
- [x] 6.8 测试：允许清单纯函数的表驱动用例；proto 映射打码；前端显示逻辑的 vitest 用例
- [x] 6.9 实现：存量清洗——已有工单 `form_values_json` 与 `resolved_params_json` 里的敏感明文替换为占位（goose 迁移，两份迁移目录同步）；开发库已执行，清洗 6 条工单 12 处，迁移前在真实数据副本上验证过；开发机遗留请求工作树已复核无明文（本地执行仓库与远端全历史均无）
- [ ] 6.10 验证：真实云上带密码申请 ECS 成功后，执行仓库、元数据库、接口响应均无明文。平台侧已走完 plan 与 apply 两段并核对：生成代码、库、接口、日志、事件、执行仓库本地与 Gitea 全历史 0 处明文；apply 在云侧被账号余额拒绝（`InvalidAccountStatus.NotEnoughBalance`），实例创建成功后的核对待账号恢复。维护者 2026-12-19 决定不充值：按量付费下单要求账户可用余额不低于 100 元，真实云上创建成功这一步不再验证，平台侧的验证到此为止。维护者 2026-12-19：先跳过，不验证

## 07-模块库与全链路一对一验证

- [x] 7.1 实现（平台侧）：定位并修正 ECS 申请在真实云上 apply 失败的平台侧原因——目录项默认镜像 ID 不存在、默认规格在测试可用区无货（`server/core/catalog/defaults.go`）、必填规则误拦可选字段（见 2.5）、状态后端弃用告警（见 5.7）
- [ ] 7.1b 待外部前提：测试账号结清欠费并充值后，在真实云上走通 ECS 与 nat-gateway（实测拦截：`InvalidAccountStatus.NotEnoughBalance`、`OperationFailed.UnpaidBillsExist`）。阿里云 CLI 实测（2026-12-19，只读接口）：账号可用余额为 -2.23 元，这是根因。此前写的"`ecs.c6t.large` 另需开通 KMS"不准确：CLI 查到 KMS 可用（`ListKeys` 成功），该规格当时的报错原因待账号恢复后核实（维护者 2026-12-19：因云账号原因暂缓。维护者充值后复测（2026-12-19）：余额 17.77 元、无代金券与信用额度，申请 ECS 仍被同一错误码拒绝（工单 922095104343146496）。也就是说卡的门槛不是"余额不为负"：按量付费下单要求账户余额（含代金券）达到最低额度（阿里云文档写的是 100 元，原文页未能直接打开核对）。VVPC、交换机、安全组三个上游曾通过平台建好并保留供查看，维护者看完后已销毁，云上与执行仓库零残留。维护者 2026-12-19 决定不充值：按量付费下单要求账户可用余额不低于 100 元，不再验证。维护者 2026-12-19：跳过，不验证
- [ ] 7.2 验证：五个模块 ×（申请 → 审批 → apply → 清单可见 → 销毁）在真实云上逐一通过，测试后零残留。VPC、vSwitch、安全组三个模块已通过；ECS 与 nat-gateway 同 7.1b，受账号计费状态阻断。维护者 2026-12-19 决定不充值：按量付费下单要求账户可用余额不低于 100 元：ECS 与 nat-gateway 不再验证，视为创建流程整体验证完成。维护者 2026-12-19：按已通过的 3 个模块记录，其余跳过
- [x] 7.3 验证：管理设置每个功能点一对一（零上下文 agent + 手册，逐项记录）。结果：主链路申请 → 审批 → 部署 → 清单 → 销毁全部通过，走查创建的资源已销毁、清单为空。走查报出的问题逐条核实后：详情页不显示失败原因、工单列表页签文案两处属实，已修（5.12、5.13）；交换机 apply 两秒失败属实，原因是模块的 `zone_id` 声明成默认空串而实际必填，开发库目录项已补默认可用区，根治在模块仓库（见 design 07）；手册 5 处描述不准，已修（5.14）；"重试后回到待审批"是设计行为，手册补充说明；下拉在自动化点击下不展开未能确认真实用户是否受影响。走查未能覆盖的点：上游未部署的告警、重复申请拦截、自审批被拒、下游依赖阻断销毁、销毁后 Gitea 目录移除
- [x] 7.4 文档：操作手册对齐新行为（重复申请拦截、资源清单详情、版本手动输入、敏感字段、ECS / NAT 的账号前提）

## 08-收口

- [x] 8.1 两轴 code-review（规范轴 / 规格轴），修复属实发现。共两轮：第一轮覆盖分支全部提交，第二轮覆盖敏感输入接线的 11 个提交。属实的代码发现全部修复——迁移 025 第一版会静默一行都不清洗、两个数据库测试的造数缺非空列（到 CI 必然失败）、解封时表单值解析失败被静默忽略、被清洗的存量值经接口回显占位符、敏感变量非空默认值被写成字面量；另修了 registry 两处错误码、资源清单的状态列与"部署于"列、lint 残留与注释里的本机路径。判断性意见里留到后续的：目标四元组类型化、handler 业务逻辑下沉、`wire_gen.go` 手工维护
- [x] 8.2 前端内嵌产物重建并提交；运行 `make build` 与 `make test`（含 `make lint`）做整体验证。结果：`make lint` 0 条；`go build` / `go vet` / 短测试 35 个包通过（本机没有 make 与 C 编译器，用等价的底层命令跑的，未带 `-race`）。含数据库的全量测试见 09 组：修完遗留问题后全部通过；短测试为 36 个包
- [x] 8.3 两轴 code-review 第三轮（范围：第二轮之后的 18 个代码提交）。属实发现全部处理：
- [x] 8.3b 实现：保存 State 后端时省略 `access_style` 却带了凭据的请求，此前校验放行、再默认成 oidc 把凭据存进去；现在在校验阶段拒绝
- [x] 8.3c 测试：上述拒绝与"省略时默认 oidc"两个真库用例（`go test ./api/connect/`）
- [x] 8.4 实现：删除目录分类前的引用计数读不到时，此前静默放行删除；现在拒绝删除
- [x] 8.4b 测试：收回目录项表的查询权限后删除必须被拒（真库用例）
- [x] 8.5 实现：`<scrubbed>` 占位符统一为 `secrets.ScrubbedPlaceholder`，迁移 SQL 的两份副本与它一致性有测试
- [x] 8.6 实现：敏感变量的默认值是否为空直接看契约值，不再看渲染后的字符串形状；补了数值与布尔默认值的用例
- [x] 8.7 测试：工单列表页签文案的 vitest 用例（页签文案抽成纯函数）
- [x] 8.8 测试：修复偶发失败的 JWT 篡改用例。原因：原用例改的是令牌最后一个 base64 字符，只有高 4 位有效，实测 500 个令牌里 23 个改完签名仍有效；改为改签名段第一个字符后 2000 个里 0 个
- [x] 8.9 文档：手册里"该规格需开通 KMS"的旧说法、依赖地址的出处两处更正；提交类型清单在三处文档里对齐（`build`）
- [x] 8.10 历史整理——已完成：lint 清理提交拆成修复与清理两个，拆出的修复带着自己的测试；三个修复提交各补上测试（连同当时测试环境需要的两处修补）。分支未推送，改写前后的最终代码只差补上去的测试（逐个提交比对）。另按维护者 2026-12-19 的决定，在推送前清洗了历史里的内网地址与旧开发库口令：51 个文件版本被替换，把占位符还原后与原文逐字节一致，其余提交的内容与说明一字未变；更正了 9 条不准确的提交说明
- [x] 8.11 两轴 code-review 第四轮（范围：wire 的两个提交）。属实的发现全部处理：
- [x] 8.11b 测试：守护测试的后半段永远为真——wire 会把 `wire.go` 的全部声明原样拷进生成物，只按名字找，注入函数不再调用 provider 也发现不了；把生成文件里的 provider 调用换成手写内联后旧测试照样通过。改为只看注入函数里的调用，并加一个"注入函数被改成手写内联后守护必须报错"的用例。`api/connect` 的 `provider_test.go` 不再跨层读 `cmd/server/wire.go` 做子串匹配，改为断言例外的构造器不会同时登记在两处
- [x] 8.11c 实现：`secrets.NewBox` 是普通构造器，从装配根移回 `core/secrets` 的 ProviderSet；重新生成后注入函数不变，`wire check` 通过
- [x] 8.11d 文档：`server/AGENTS.md` 的扩展指南与目录树、`CONTRIBUTING.md` 的目录表、`api/connect/provider.go` 的包注释、装配根与 `SetInventoryCollector` 的注释、`docs/architecture.md` 里"纯 ProviderSet 聚合"的说法，都与装配根的实际做法对齐
- 判断性意见里留到后续的：事件总线目前没有任何发布方，D5 的审计注册是空转的；凭据存储"缺主密钥时随机生成一把"写死为开启，非开发环境缺 `AETHER_SECRET_KEY` 不会拒绝启动（早于本轮范围，已报告维护者）；`identity.ProviderSet` 在生成的装配里已不可达；`wire_gen.go` 头部的 `go:generate` 指向的不是钉住的那个命令；主 change 的运维手册与任务清单里仍有"手工维护 `wire_gen.go`"的旧说法（受保护文档，待维护者决定）
- [x] 8.12 整体评估（DDD 视角）：三个互不相通的子代理分别查领域层、外层、设计文档，主会话对结论所依赖的发现逐条对照代码核实，文档见 `docs/01-DDD一致性评估.md`。结论：分层骨架与纯逻辑部分符合设计，工单主业务没有按领域组织。维护者 2026-12-19：查出的问题在 MVP 分支上修完，结构调整另行立项。其中属于缺陷的两处行为及其处理：
- [x] 8.12b 实现：审批后的 apply 此前在两种情况下会"重新 plan 并自动执行"（`terraform apply -auto-approve`）——找不到已审批的 plan，或 plan 过期；设计 D21 明确禁止 apply 时重新 plan。现在：找不到 plan 直接拒绝（`terramate.ErrPlanMissing`）；plan 过期时重新生成一份，与已审批的变更逐项比较（每个资源的动作与执行后的状态），一致才执行新生成的 plan，不一致报 `terramate.ErrPlanDrifted`，工单按可重试失败处理，重试后重新走 plan 与审批。新建资源首次部署是否会过期取决于环境（见 8.12g），所以保留带核对的兜底而不是一律拒绝。执行的是重新生成的 plan 时，时间线里留一条说明（`server/core/terramate/runner.go`、`server/core/orchestrator/pipeline.go`、`events.go`）
- [x] 8.12c 测试：`TestRunApply_ApprovedPlanOnly`（没有 plan、过期且一致、过期但值不同、过期但动作不同，四种结果的表驱动用例）、`TestPipeline_RecordsReplannedApply`、`TestEventLogger_NoteRow`；原先把旧行为钉死的 `TestRunApply_FallsBackToFreshApplyOnStalePlan` 替换掉。改动前新用例因"错误类型不存在"失败，实现后通过（`go test ./core/terramate/ ./core/orchestrator/`）
- [x] 8.12d 实现：销毁资源栈前的下游依赖检查在查询出错时改为拒绝销毁，此前是记一条日志后放行；读取过程中出错同样拒绝（`server/api/connect/lifecycle.go`）
- [x] 8.12e 测试：收回依赖表的查询权限后，销毁必须被拒绝且资源栈记录还在（`TestDestroyStack_DependencyGateFailsClosed`，真库用例）。改动前该用例失败：检查被跳过，流程走到了下一步
- [x] 8.12f 文档：`server/AGENTS.md` 里"按服务名前缀校验 admin 角色"与事实不符，改为如实写明 MVP 阶段没有角色校验；操作手册补充「权限校验」一行（身份由调用方自报，管理类接口没有角色校验，服务只能部署在可信网络内）
- [x] 8.12g 验证：真实云上用 VPC 走了两遍申请 → 审批 → 部署 → 清单 → 销毁，一遍用 `dev`，一遍用从未用过的环境标识（状态文件全新）；两遍都成功，云上与清单零残留。两遍里已审批的 plan 都直接执行成功、没有过期，所以"过期后核对"这条分支没有被真实触发，只有单元测试覆盖

## 09-遗留数据库测试与仓库卫生

维护者 2026-12-19 指示：账号相关的验证暂缓，其余提出的问题修复。

- [x] 9.1 实现：共享的测试库容器自行终止——启动 15 分钟后退出并自动删除，已停止的容器会被重建。此前每个测试进程都在远程 Docker 主机上留下一个运行中的容器（一轮全量测试留下 42 个）（`server/pkg/db/testdb.go`）
- [x] 9.1b 测试：`TestStartContainer_SelfTerminatesAndIsReplaced`（`go test ./pkg/db/`，需 Docker）
- [x] 9.2 实现：修三处被旧测试暴露的产品缺陷——保存 State 后端时省略的 `access_style` 没有落到默认值，接口调用方得到内部错误；销毁接口的下游依赖拦截排在了"本节点未配置销毁"和确认组件名之后，与手册不符；`ModuleRepo.ListByDynamicFilter` 的查询缺 `module_path` 列
- [x] 9.2b 测试：三处的复现用例都是此前从未运行过的数据库用例（`go test ./api/connect/ ./data/repo/`）
- [x] 9.3 测试：修好 11 个从未运行过的旧数据库用例（初始化 id 生成器、造数补齐后来加的非空列与检查约束、避开迁移自带的种子、更新用例传整行、删掉自相矛盾的断言）。含数据库的全量测试（远程 Docker）首次全绿：35 个包，0 失败
- [x] 9.4 文档：`CONTRIBUTING.md` 的提交规范对齐 `openspec/config.yaml` 与 `server/AGENTS.md`
- [x] 9.5 实现：`server/AGENTS.md`、`server/config.yaml`、`server/.env.example` 不再含内网地址与开发库口令。开发库地址与口令改由 `AETHER_DATA_DATABASE_HOST` 与 `AETHER_DATA_DATABASE_PASSWORD` 提供，缺省时工具直接报错退出；`server/AGENTS.md` 里关于测试容器命名与清理的两处说明已更正
- [x] 9.6 测试：`wire_gen.go` 的装配有测试守护（现为 `TestWiring_KeepsCompositionRootWiring`，`go test ./cmd/server/`）：`wire.go` 丢掉任何一处 setter 调用，或生成物的注入函数不再调用对应的 provider，都会失败
- [x] 9.7 实现：两份历史评估记录（`iac-self-service-platform/assess/mvp-end-to-end-audit-20260716.md`、`platform-db-schema/audits/audit-honest-assessment.md`）里的 3 处内网地址替换为占位符（维护者 2026-12-19 决定修改）
- [x] 9.8 实现：开发库口令已轮换。维护者 2026-12-19 先决定暂缓，随后改为现在做。做法：在远程主机的 `aether-postgres` 容器里执行 `ALTER USER`，新口令随机生成，只写入本机不入库的 `server/.env`。验证：新口令可用；git 历史里的旧口令被数据库拒绝；服务已用新口令重启并正常读库
