# 01-DDD 一致性评估

> 写于 2026-12-19。只读评估：结论用来决定后续怎么走，本文档本身不改代码。评估对象是 `server/`（Go 后端）；前端 `web/` 不在本次范围。

## 1. 结论

**问题**：当前的设计与代码是否符合 DDD（领域驱动设计），是否符合仓库自己写下的架构设计。

**结论：分层骨架符合设计，纯逻辑部分质量好；产品最核心的业务没有按领域组织。** 按 DDD 衡量是「部分符合」：

| 方面 | 评价 | 依据（出处见第 4 节） |
|---|---|---|
| 分层骨架 | 好 | 目录分层、依赖注入、SQL 集中管理（sqlc）、测试与代码同目录，都按设计文档落地；传输层类型没有渗入领域层和数据层 |
| 纯逻辑部分 | 好 | 代码生成、表单校验、路径计算、状态机是纯函数，测试扎实（`core/codegen`、`core/catalog`、`core/stackmodel/pathgenerator`、`core/orchestrator/state_machine.go`） |
| 核心业务是否形成领域模块 | 差 | 工单的受理、审批、执行、销毁散在三处：接口层 `api/connect/lifecycle.go`（2100 行）、数据层 `data/repo/lifecycle.go`、编排包 `core/orchestrator`。48 个接口里只有 9 个把主要动作交给领域层 |
| 领域层是否独立 | 中下 | `core` 里有 22 条直接写的 SQL；5 个包依赖数据层、6 个文件使用数据库生成的行类型，违反工程契约自己写的「core 不直接依赖 pkg/db」 |
| 一个领域一个文件夹 | 部分 | 约 19 个业务领域里，只有代码生成、执行、漂移检测（未接线）完全在一个文件夹里；11 个设计中的领域是空占位 |
| 用词是否统一 | 中 | 同一个词有两种含义（`stack_id`、`component`）、同一个东西有多个名字（工单 / request / 申请）、同一组常量抄了多份（状态清单、`__upstream_` 前缀） |
| 测试 | 中上 | 领域层测试质量好；接口层 48 个接口里 36 个没有任何测试调用，审批决定与取消工单都没有测试 |

一句话：框架是对的，砖块（纯逻辑）是好的，但承重墙（工单这条主业务）没有砌在它该在的位置上。

## 2. 评估依据与方法

**依据有三层：**

1. 维护者的要求：客观评价是否符合 DDD；维护者的预期是「一个领域一个子文件夹，例如在 `core` 层下」。
2. 仓库已写下的架构设计：`AGENTS.md`、`server/AGENTS.md`、`openspec/config.yaml` 的 rules、主提案 `design.md` 的 D1–D30、已归档的 `platform-tech-stack-and-scaffold` 的 D31–D45、本 change 的 D46–D53、`docs/00-工程契约.md`、`docs/03-平台代码与脚本目录.md`、主 specs。从中整理出 46 条结构规则（R1–R46）。
3. DDD 的通行做法，归纳为六点：领域层不依赖基础设施与传输层；业务规则属于拥有该概念的领域包；用词统一；每个领域内聚在一个文件夹、领域之间通过窄接口来往；领域声明自己需要的持久化、实现放在外面；规则尽量是不带副作用的纯函数。

**方法：** 三个互不相通的子代理分别查领域层、外层、设计文档，各自独立给出带文件行号的报告；主会话对结论所依赖的发现逐条对照代码核实。第 4 节的「核实」列区分「已核实」（主会话对照过代码）与「报告」（子代理给出证据位置，主会话未逐条复核）。

**计数口径：** SQL 条数按非测试文件里 `SELECT / INSERT INTO / UPDATE … SET / DELETE FROM` 开头的语句计；「接口」指 proto 定义的 RPC 方法。

## 3. 领域地图：每个领域的代码今天在哪里

| 领域 | 今天的代码 | 状态 |
|---|---|---|
| 模块注册 | `core/registry`；接口层 `registry.go`（9 条 SQL，含「追加依赖」整段用例）；`data/repo/module*.go`；sqlc 三个文件 | 散落 |
| 服务目录 | `core/catalog`；`catalog.go`、`catalog_admin.go`；分类与可见性规则在 `lifecycle.go`、`admin.go` | 基本在一个文件夹，两处规则外泄 |
| **工单（受理、执行、销毁）** | `core/orchestrator`（状态机、流水线）；`api/connect/lifecycle.go`（约 25 条 SQL）；`data/repo/lifecycle.go`（19 条 SQL，含 git 命令行）；没有 sqlc 查询 | **散落在三层、五个包** |
| 审批 | `core/orchestrator/approval.go`；规则在 `lifecycle.go`；`core/approval` 是空的 | 散落；设计中的文件夹是空的 |
| 代码生成与参数解析 | `core/codegen`；一部分参数与标签规则在 `core/orchestrator/resolver.go` | 基本在一个文件夹 |
| 栈身份 | `core/stackmodel/pathgenerator`；`resolver.go`；`data/repo/lifecycle.go`（第二次计算） | 三处 |
| 资源清单 | `core/terramate/inventory.go`；`lifecycle.go`、`stack_inventory.go`；`data/repo/lifecycle.go` | 散落 |
| 云账号、授权、凭据 | `core/cloudcreds` 是空的；`core/secrets`；`admin.go`、`entitlement.go`；`data/repo/credentials.go`；`resolver.go` | 散落；设计中的文件夹是空的 |
| State 后端 | `core/adapters/state`（未接线）；`admin.go`；`resolver.go`；代码生成模板 | 散落 |
| 团队、项目组、空间 | `core/tenancy`（生产环境从不构造）；`admin.go` 里直接写 SQL | 实际逻辑在接口层 |
| 环境与租户 | `core/envtenant` 是空的；只有仓储文件，没有读取方 | 没有领域代码 |
| 身份与权限 | `core/identity`（无生产调用方）；`internal/auth`、`internal/middleware` | 分散，且未启用 |
| Git 工作仓库 | `core/workspace`（go-git）；`data/repo/lifecycle.go`（git 命令行，生产实际走这条） | 两套实现 |
| 审计与事件 | `core/audit`、`core/events`；`request_events` 有三个写入方 | 散落 |
| 执行（Terramate / Terraform） | `core/terramate` | 一个文件夹（端口、执行适配、运行策略、解析混在一起） |
| 漂移检测 | `core/drift` | 一个文件夹，未接线 |
| 分层规则 | `core/stackmodel/layer`（未接线）、`granularity`（未接线）；层名写死在四处 | 散落 |

## 4. 发现

### 4.1 做得对的

- 领域层没有引入任何传输层类型（connect、gin、proto），测试也没有。
- 纯逻辑模块的测试从对外接口进入、用表驱动，覆盖充分。
- D1 边界（不 import terramate 内部包）成立，全仓没有一处违规。
- 依赖注入把装配集中在一处，生成物有守护测试。

### 4.2 结构与设计、DDD 不符之处

| 编号 | 发现 | 依据 | 核实 |
|---|---|---|---|
| S1 | 工单这条主业务没有归属：受理 17 步、销毁 11 步全在接口层 handler 里，除重复拦截外都是直接写 SQL；接口层文件头却写着「业务逻辑在 orchestrator」 | `api/connect/lifecycle.go:181-434`、`:1941-2075` | 已核实 |
| S2 | `core` 反向依赖数据层：`catalog`、`registry`、`stackmodel/layer`、`tenancy`、`terramate` 五个包 import `data/repo`；`catalog`、`identity`、`orchestrator`、`registry`、`stackmodel/layer`、`tenancy` 六个文件 import `pkg/db/generated`。根因是这两个方向的依赖形成了近环，查询只好挪到别处 | `core/orchestrator/resolver.go:4-7`、`data/repo/lifecycle.go:8-11` | 已核实 |
| S3 | `core` 里有 22 条直接写的 SQL：`orchestrator/resolver.go` 13、`identity/service.go` 7、`audit/logger.go` 1、`workspace/manager.go` 1 | 违反 `server/AGENTS.md`「core 不直接 import pkg/db」与「数据访问归 data/」 | 已核实 |
| S4 | 接口层约 60 条直接写的 SQL（`lifecycle.go` 约 25–27、`admin.go` 25、`registry.go` 9、`entitlement.go` 1），涉及 17 张表；48 个接口里 39 个的主要逻辑不在领域层 | 违反「handler 是薄包装」 | 已核实（条数）；接口数为报告 |
| S5 | 数据层带着业务规则：栈身份在 `data/repo/lifecycle.go:407-465` 又算了一遍，且与 `resolver.go` 的行为不一致（一边有写死的兜底模板，一边没有）；「进行中」状态清单在 `data/repo/duplicatetarget.go` 和 handler 里各抄一份 | 违反「Repo struct 薄包装」；D24 要求单一的 PathGenerator | 已核实 |
| S6 | 18 个仓储里 11 个生产环境从不构造（环境、租户、团队、项目组、空间、栈、分层规则等）；`core/tenancy`、`core/identity`、`core/stackmodel/layer` 构造了但没有调用方 | 死代码与「已交付」的文档表述不符 | 已核实 |
| S7 | sqlc 覆盖不全：迁移建了 35 张表，sqlc 查询文件只有 15 个；工单、审批、凭据、云账号、State 后端等 20 张表完全没有 sqlc 查询 | 与「SQL 真相源，每表一个」不符 | 已核实 |
| S8 | 栈身份在两处独立计算，流水线里第三次重算 | `core/orchestrator/pipeline.go:399-412` | 已核实 |
| S9 | 层名写死在四处：`pathgenerator.LayerPathTemplate`、`drift/scheduler.go`、`tenancy/ownership.go`、`registry.go` | D24「不硬编码层名」 | 已核实三处 |
| S10 | 合并推送在生产里走的是数据层的 git 命令行，设计指定的 go-git 实现 `core/workspace.SquashMergeAndPush` 没有调用方 | D4 | 已核实 |
| S11 | `internal/` 里有业务规则：`internal/auth/rbac.go`（无调用方）；proto 与数据库的转换函数堆在 handler 里，`internal/mapping` 是空的 | 违反「internal 不装业务逻辑」 | 已核实前者 |
| S12 | `core` 下 11 个空占位包：`ai`、`approval`、`cloudcreds`、`cmdb`、`crypto`、`envtenant`、`executor`、`finops`、`gate`、`importer`、`store` | — | 已核实 |

### 4.3 用词不统一

| 概念 | 现状 | 核实 |
|---|---|---|
| `stack_id` | 接口里是资源栈记录的雪花 ID；表里是按路径推导的 Terramate 标识；`__upstream_*` 表单值用的是前者 | 报告 |
| `component` | 术语表定义为「栈里的模块实例」；代码里是目录项显示名的别名，同时被当作 Terraform 模块块名，依赖匹配又假定它等于模块名 | 报告 |
| 工单 | `requests`、`LifecycleRequest`、「工单」、「申请」并用；包叫 `orchestrator`，规格叫 `lifecycle-api` | 已核实（本评估的术语决定见交接记录） |
| 状态拼写 | 工程契约用连字符（`pending-admission`），代码存下划线（`pending_admission`）；plan 产物的状态取值两边不同 | 报告 |
| `__upstream_` 前缀 | 服务端四处各写一遍 | 已核实 |
| 默认租户 `platform-default` | 两处各写一遍 | 已核实 |

### 4.4 行为与设计决策不符之处

这些不是结构问题，是「设计说必须、代码没做到」。标注了本次是否处理。

| 编号 | 行为 | 对应决策 | 处理 |
|---|---|---|---|
| B1 | 审批后执行时，找不到已审批的 plan 或 plan 过期，会重新 plan 并自动执行 | D21 明确禁止 apply 时重新 plan | **已修**，见第 5 节 |
| B2 | 销毁资源栈前的下游依赖检查在查询出错时放行 | 高危操作的安全检查 | **已修**，见第 5 节 |
| B3 | 角色权限没有启用：身份由请求头自报，权限拦截器直接放行，管理类接口没有校验 | 提案列为「不做」（Phase 2）；但 `server/AGENTS.md` 原先写着「按服务名前缀校验 admin 角色」 | 文档已改为如实；功能属 Phase 2 |
| B4 | 审批人不校验是否属于申请团队，注释称 Phase 2 | 规格 `request-orchestration` | 未修，待定 |
| B5 | 环境与租户的绑定关系没有任何代码读取，申请时不校验 env、tenant | D27 | 未修，待定 |
| B6 | 代码生成后没有执行 `terraform fmt` | D19 ⑦ | 未修，待定 |
| B7 | State 后端允许 `local`，模板在没有后端配置时回退到 `local` | D6「禁止 local backend 进入生产」 | 未修，待定 |
| B8 | Terramate 可执行文件没有 sha256 校验 | D30 ③ | 未修，待定 |
| B9 | plan 与 apply 共用同一个工作目录，中间不释放；`ReleaseWorktree` 没有调用方 | D21 | 未修，待定 |
| B10 | 执行器抽象缺失：`core/executor` 是空的，流水线的端口直接传本地目录 | D20 | 提案列为「不做」 |
| B11 | 审批前的准入门没有建模 | D21 | Phase 1 取舍 |
| B12 | 溯源不是按变量记录来源与优先级，只存整层输入 | D28 | 未修，待定 |
| B13 | `stack.tm.hcl` 缺 `watch`，tag 写法与 D29 不一致 | D29 | 报告，待定 |
| B14 | 云账号的引导凭据一次调用即保存，没有双人审批 | D23 | 报告，待定 |
| B15 | 创建、取消、审批、销毁都不写审计行；事件总线没有任何发布方，审计处理器的注册是空转的 | 规格 `event-audit` | 已核实写入点只有一处 |
| B16 | 并发创建同名凭据时的兜底调用传的编号是 0，等于什么都没做；结果是调用方收到报错、重试即可，不产生错误数据 | — | 已核实；该分支在测试里无法稳定触发，按「没有复现测试不顺手修」不改 |
| B17 | 销毁是硬删除资源栈记录，没有留痕 | 与「已应用的栈不可变」的注释矛盾 | 报告，待定 |

### 4.5 文档与代码不一致

- 根 `AGENTS.md` 与 `openspec/config.yaml` 写「web 前端规划中」，实际已实现并随服务嵌入。
- `CONTRIBUTING.md` 与主 spec 写 `api/{http,grpc}`，实际是 `api/{http,connect}`。
- 端到端测试的位置在三份文档里写了三个不同路径，实际在 `server/e2e`。
- 主 spec 仍写 `platform/`、`cmd/platform`、`internal/micro/`，均已被后续决定取代。
- `docs/03` 标注 `core/store` 已废弃，包仍在仓库里。
- 若干 spec 仍用 `bundle`，术语表已于 2026-07-16 改为 `space`。
- 主 change 的运维手册与任务清单仍写着「手工维护 `wire_gen.go`」（受保护文档，待维护者决定是否修改）。

## 5. 本次在 MVP 分支上修复的

| 修复 | 做法 | 验证 |
|---|---|---|
| B1 | 找不到已审批的 plan 直接拒绝；plan 过期时重新生成一份，与已审批的变更逐项比较（每个资源的动作与执行后的状态），一致才执行新 plan，不一致按可重试失败处理（重试后重新 plan 与审批）。执行的是重新生成的 plan 时，时间线里留一条说明 | 表驱动单元测试四种结果，改动前失败、改动后通过。真实云上用 VPC 走了两遍申请 → 审批 → 部署 → 清单 → 销毁（其中一遍用从未用过的环境标识，状态文件全新），均成功、零残留。两遍里 plan 都没有过期，所以「过期后核对」这条分支没有被真实触发，只有单元测试覆盖 |
| B2 | 依赖检查查询出错、或读取过程中出错，都拒绝销毁 | 真库用例：收回依赖表的查询权限后销毁被拒，资源栈记录还在；改动前该用例失败 |
| B3 的文档 | `server/AGENTS.md` 与操作手册如实写明权限校验未启用、服务只能部署在可信网络内 | — |

为什么 B1 不能简单改成「过期就拒绝」：旧代码的注释记载，全新的资源栈首次部署时，plan 会把初始状态写入远端并改变状态版本，审批时保存的 plan 到执行时必然过期；如果直接拒绝，新建资源会全部部署失败。本次真实云验证没有复现这个现象，但代码保留了带核对的兜底，避免在会复现的环境里把新建资源堵死。

## 6. 未修复、建议后续处理的

按影响排序，供下一个提案取舍。这些大多是功能缺失或阶段取舍，不是一两行能改掉的缺陷。

1. **B3、B4 身份与权限**：启用真正的登录与角色校验之前，管理类接口对任何能访问服务的人开放。这是部署边界问题，应最先明确。
2. **S1、S2、S3、S5 工单主业务的归属与领域层的反向依赖**：已在之前的对齐中定下做法（受理下沉为 `core/request`、身份收敛到 `core/stackmodel`、领域层自己声明查询）。S2 的近环是 S1 的根因，应先解。
3. **S7 sqlc 覆盖**：搬 SQL 之前先把 sqlc 按真实 schema 重新生成。
4. **B15 审计**：工单的创建、取消、审批、销毁应有审计行。
5. **S6 死代码**：11 个从不构造的仓储、三个没有调用方的 core 包，逐个决定接线还是删除。
6. 其余 B 类逐条由维护者决定做或记为已知边界。

## 7. 关于「一个领域一个子文件夹」

- 维护者的预期是一个领域在一个子文件夹里，例如 `core/<领域>/`。
- 现有设计文档没有把这一点写成规则，而且明确允许一个领域下再分子包（`stackmodel/{pathgenerator,granularity,dependency,layer}`、`codegen/{…}`）。
- 本次评估按「一个领域在 `core` 下只有一个顶层文件夹，里面可以有子文件夹」来衡量，这与现有文档不冲突。是否要把它写成硬规则，由维护者在下一个提案里决定。

## 8. 评估的局限

- 只读评估，没有运行代码来验证行为；行号对应评估时的代码（分支 `feat/mvp-close-out`，2026-12-19）。
- 标「报告」的条目来自子代理，附有证据位置，主会话未逐条复核。
- 没有评估前端 `web/`，也没有比较前端用词与后端术语表。
- 没有逐个核对主提案 `design.md` 之外的设计文档（`docs/02`、`04`、`08`、`09`、`10` 未打开）。
