# 实现任务清单

> 按 `## 01-功能模块` 分组，依赖从上到下递增。每组含"实现 + 测试 + 脚本（如适用）"。
> 包结构对应 `docs/03-平台代码与脚本目录.md`；上线阶段对应 `design.md §06`。

## 00-并行 Stream 拆解（交付规划）

> 21 模块按依赖关系拆为 7 个 Wave，同 Wave 内可并行。关键路径：`01→05→06→08→10`（主干闭环 ~5 Wave）。

| Wave | 可并行模块 | 依赖 | 说明 |
|------|-----------|------|------|
| **W1** | 01 骨架 ‖ 02 DB ‖ 03 模块注册 ‖ 04 分层模型 | 无 | 4 路并行启动，2 周内完成 |
| **W2** | 05 codegen ‖ 07 执行目录 ‖ 09 API/RBAC ‖ 13 工具链/Executor | 05←01+04, 07←01, 09←02, 13←01+07 | 4 路并行 |
| **W3** | 06 编排引擎 ‖ 11 身份同步 | 06←05+02, 11←02+09 | 2 路并行 |
| **W4** | 08 状态/漂移 ‖ 12 审批 ‖ 18 CMDB/FinOps | 08←06+07, 12←09+11, 18←03+06 | 3 路并行 |
| **W5** | 10 前端/e2e ‖ 14 存量导入 ‖ 16 CICD ‖ 19 云凭据 | 10←主干闭环, 14←03+06+08, 16←09+12+11, 19←03+06+11+18 | **主干闭环验证（W5 是里程碑）** |
| **W6** | 15 扩展验证 ‖ 17 CLI/AI ‖ 20 env/tenant | 15←扩展闭环, 17←09+11+12, 20←02+04+16+18 | 3 路并行 |
| **W7** | 21 tag/param pipeline | ←03+05+17+20 | 参数解析管道（D28），最后集成 |
| **W8** | 22 API/Schema 契约 ‖ 23 PR/RunHooks ‖ 24 平台运营 ‖ 25 企业证据链 | Phase 0 契约先行；Phase 2+ 扩展 | 商业级平台能力 |

**团队分工建议**：
- **后端 A**（主干）：01→05→06→08→10→14→15
- **后端 B**（治理）：02→09→11→12→16→17
- **后端 C**（执行层）：07→13→19→20
- **DB/infra**：02→04→18→21
- **前端**：等 W4 启动 10，后续持续迭代

## 00b-Phase 1/2/3 简化策略（避免过度设计，每阶段先收价值再扩功能）

> 回应架构评估 §4.5 过度设计清单 + §11 三阶段实施路线。目标架构 D1-D30 不变，但实现按阶段递进。

| 模块 | Phase 1 简化（0-6月） | Phase 2 完整（7-12月） | Phase 3 高级（13-18月） |
|------|----------------------|----------------------|----------------------|
| codegen (D19/D28) | **5 阶段简化**（contract+defaults+governance+user+dependency），可映射到 S1-S9 | **9 阶段管道**完整 + provenance | — |
| 审批 (D11/D21) | **单 pre-apply 门** + 多人或签，不上会签/条件/超时 | 双门禁 + 会签 + 条件 + 超时升级 | 可视化建模或 Temporal（如需） |
| Executor (D20) | **仅一个模式**（process 或 k8s 二选一，默认 process） | + 第二模式（按生产隔离需要） | + container / remote（按需） |
| BuildDriver (D22) | **仅 docker** | — | + buildah / kaniko（按需） |
| StateMover (D26) | **人工 SOP only**，feature_flag=off | MigrationPlanner + 影响面报告 + 人工执行 | feature_flag 可开 + 半自动（必须 plan=0 + 双人） |
| Layer 模型 (D24) | **hard-code 三层**（global/middleware/application）+ D29 layer-first Path Contract | D24 可配置 + path_template 自由 | StackGranularity 多策略 |
| OIDC (D10/D10.1) | **单 issuer** + claim_mapping | + SCIM + 飞书/钉钉 | 多 issuer 联邦 + CAS 代理 |
| CLI/AI (D17) | — | tm CLI + AK/SK（不含 AI） | tm ai + MCP + Skills |
| 多云 | 仅 alicloud | + AWS | + Azure |
| 安全 (D30) | 占位符 + 日志脱敏 | + Break-Glass + state 加密 | + IAM 聚合校验 + sha256 pin |
| CMDB/FinOps | apply 后资源索引（CMDB index） | + reconcile + 基础成本视图 | + 账单核销/优化建议/孤儿 inventory |
| 存量导入 | `managed-readonly` 观察纳管 | `managed-changeable` 受控变更 | `standard` 完全标准化 |

**Phase 1 风险护栏**：仅 dev/staging 环境；destroy 强制人工 SOP；容量 < 50 stack / < 5 并发。
**Phase 1 主链路**：`CatalogItem → Request → Codegen → Git pinned_commit → plan artifact → pre-apply 审批 → apply → reconciling → succeeded`。

**Phase 1 feature flag 约束**：PR-first、Run Hooks、Scheduled Runs、Environment Promotion、AI/MCP、半自动 StateMover、FinOps 优化建议、孤儿自动释放默认 `off`。Phase 1 只允许保留接口占位、schema 预留和观测字段，不能进入主链路阻塞条件；任何 Phase 2+ 能力若要提前试点，必须满足“不改变主链路状态机、不新增强同步依赖、不影响 golden path SLA”。

## 00c-Phase 0 Contract Freeze（已拆分到独立 change）

> **已拆分**：Phase 0 契约冻结独立为 `openspec/changes/platform-contract-freeze/` change。
> 本节保留作为索引，实际 task 在独立 change 中执行并归档。
> 分支：`feat/phase0-contracts`（已合并）+ `feat/contract-fixup`（契约文档对齐）。
> 原始设计参考：`docs/00-工程契约.md`、`docs/12a-状态机测试矩阵.md`。
>
> **契约范式变更（D1 Connect-native）**：原 0.1/0.3/0.4 设想的 openapi.yaml / protocol-mapping.md / schemas/*.schema.json 已废弃——proto 是唯一契约源，Connect-RPC 原生覆盖 gRPC/gRPC-Web/Connect-JSON。下面任务编号保留以便回溯，但产出物以独立 change 实际交付为准。

- [x] 0.1 ~~产出 `contracts/openapi.yaml`~~ → **改为 Connect-native**：proto 是唯一契约源，不手写 openapi.yaml（D1）。若未来需要 REST 文档，用 `protoc-gen-openapi` 从 proto 自动生成
- [x] 0.2 产出 `contracts/platform/v1/{common,lifecycle,catalog,cloud}/{srv,dto}.proto`（域目录 × srv/dto/enum 分离；6 service / 21 RPC）
- [x] 0.3 ~~产出 `contracts/protocol-mapping.md`~~ → **废弃**：Connect-RPC 单 handler 原生覆盖三协议，无需手写映射文档
- [x] 0.4 ~~产出 `contracts/schemas/*.schema.json`~~ → **废弃**：消息定义即 proto message，前端用 connect-es 自带类型，无需手写 JSON Schema
- [x] 0.5 ~~产出 `contracts/error-codes.yaml`~~ → **改为 proto enum 单源**：错误码身份由 `common/enum.proto` 的 ErrorCode enum 定义（buf 生成），传输语义（gRPC Code/retryable/HTTP status）调用时传 + 从 Code 派生，对标 kratos/ferret
- [x] 0.6 产出 `contracts/fixtures/state-machine/main-lifecycle.json`：17 test cases（RLC/ERR/IDEMP/CONC/EXPR）
- [x] 0.7 产出 `contracts/fixtures/adapter/terramate-adapter.json`：4 golden cases（plan/saved-plan apply/drift/import），明确 forbidden command，禁止 Orchestrator 绕过 Terramate
- [x] 0.8 产出 `contracts/fixtures/walking-skeleton/seed-data.json`：tenant/env/team/bundle/catalog/module/cloud grant/toolchain/path/approval/plan artifact seed
- [ ] 0.9 完成首云账号 bootstrap 演练：secret store、OIDC trust、execution role、`team_cloud_grants` → **推迟到 Wave 5（依赖 19 云凭据）**
- [ ] 0.10 完成 Day-1 资源栈 bootstrap：Global VPC seed stack、outputs 校验 → **推迟到 Wave 5（依赖 03 + 06）**
- [x] 0.11 跑通 walking skeleton：Request → Codegen → Git → Plan → Approval → Apply → Reconcile → *（W12-W14 真实阿里云 E2E 全链路验证：VPC→VSwitch→SG→ECS plan + 逆序销毁零残留）*推迟到 Wave 5 主干闭环验证**
- [ ] 0.12 验收：契约层（0.1-0.8）已在本 change 完成；运行时验收（0.9-0.11）推迟到 Wave 5

## 01-平台骨架与适配器接口

> **路径对齐**：原 `platform/` 已演进为 `server/`（见 docs/03 §演进注记、design D2）。业务域落 `server/core/`，基建落 `server/internal/`。task 1.1 的二进制骨架已由脚手架阶段完成（`server/cmd/{server,aether,migrate}`），本模块聚焦适配器接口 + TerramateAdapter。
>
> **实现状态**：task 1.2-1.5 已由子提案 `w1-adapter-interfaces` 完成（feat/w1-adapter-interfaces 分支，15/15 tasks done）。task 1.6（配置脚本）推迟到 W2。

- [x] 1.1 ~~新增 `platform/` 顶层目录与 `platform/cmd/platform` 二进制骨架~~ → **已由脚手架完成**：`server/cmd/server`（HTTP server 启停/健康检查/配置加载）、`server/cmd/aether`（CLI）、`server/cmd/migrate`（迁移 runner，go:embed）
- [x] 1.2 在 `server/core/adapters/{git,state,policy,cost,notify,cloud}` 定义可插拔适配器接口（见 docs/03 §2），各提供 noop/stub 默认实现 ← 完成于 `w1-adapter-interfaces`
- [x] 1.3 定义 `server/core/terramate` 的 `TerramateAdapter` 接口与 exec 默认实现（封装 `terramate run/generate` 子进程调用、退出码与 stdout/stderr 捕获）—— D1 边界的代码守护 ← 完成于 `w1-adapter-interfaces`
- [x] 1.4 修复 D1 lint：当前 `.golangci.yml` depguard 配置存在但 AGENTS.md 自认失效（terramate 不在 go.mod 时被 typechecker 静默丢弃）；补独立 lint test（如 `server/internal/audit/d1_guard_test.go`）确保 `server/**` 不得 import terramate 内部包 ← 完成于 `w1-adapter-interfaces`
- [x] 1.5 测试：`go test ./server/core/adapters/... ./server/core/terramate/...`（接口契约 + exec 适配器用 fake terramate 脚本断言）← 完成于 `w1-adapter-interfaces`
- [ ] 1.6 脚本：在 `scripts/初始化/` 增加平台配置加载与适配器装配辅助脚本骨架 ← 推迟到 W2

## 02-元数据存储与迁移

> **路径对齐**：迁移 runner 已由脚手架完成（`server/cmd/migrate`，go:embed `migrations/*.sql`）。pgxpool provider（`server/data/data.go`）+ sqlc 三件套（`server/pkg/db/`）已配好。
>
> **实现状态**：task 2.1-2.3 已由子提案 `w1-db-store` 完成（feat/w1-db-store 分支，49/49 tasks done；migration 013 补齐 env/tenant/binding/tag_policies 4 张表 + 15 个核心实体 sqlc query + 15 Repo struct + query_wrapper 动态查询 + dbset + 测试；经 2 轮 code review 修复 16 个 finding）。task 2.4（迁移脚本）推迟到后续。

- [x] 2.1 ~~选定元数据 DB（PostgreSQL），在 `server/core/store` 建立访问层与连接池~~ → **DB + 连接池已由脚手架完成**（`server/data/data.go` pgxpool + `server/pkg/db/` sqlc）；本 task 聚焦 `server/data/repo/`（混合范式 Repo struct 薄包装 `*generated.Queries` + 跨表事务 + 动态查询）落地 ← **架构演进**：原 `core/store` 改为 `data/repo/`（对齐 w1-db-store 提案的 ferret × DIP × sqlc 混合范式决策，DIP 依赖方向正确）← 完成于 `w1-db-store`
- [x] 2.2 在 `server/cmd/migrate/migrations/` 编写初始 schema 迁移，落地 `docs/04` Phase 1 必需表 ← 完成于 `w1-db-store`（migration 013 补齐 environments/tenants/environment_tenant_bindings/tag_policies；其余 25 张表已由 migration 001-012 落地；身份/编排/漂移/审批表推迟 W2）
- [x] 2.3 测试：`go test ./server/data/repo/... ./server/data/...`（Repo CRUD + 业务唯一约束 + 跨表事务 + 动态查询 + 迁移 up/down 幂等）← 完成于 `w1-db-store`（query_wrapper 10 测试全过 + module/environment Repo 测试；DB 测试 -short skip，CI 跑）
- [ ] 2.4 脚本：在 `scripts/迁移/` 产出 schema 初始化与迁移执行脚本 ← 推迟到后续

## 03-模块注册与服务目录

> **路径对齐**：proto 契约已冻结（`contracts/platform/v1/{registry,catalog}/`）。`server/core/catalog/validator.go`（D40 JSON Schema 校验）已实现，与 task 3.3 互补。`server/api/connect/catalog.go` 是静态占位 handler。

- [x] 3.1 实现 `server/core/registry`：注册 Git 模块、版本管理、拉取并解析 `variables.tf` 生成 `variables_contract_json`（+ `versions.tf` 提取 `providers_json`，Gap 1 修复）；MVP 只支持 git 源（`source_type='git'`），TF Registry 源（`source_type='registry'`）W2 扩展（doc 09 §6.1）；private repo 凭证 MVP 用 env 变量，W2 补 credentials 表 kind='git'（doc 06 §4a）
- [x] 3.2 实现注册时校验：调用 `terraform validate`（可选 `init`），状态机 `pending-validation → validated | validation-failed`
- [x] 3.3 实现 `server/core/catalog`：发布目录项、从契约裁剪 `form_schema_json`、维护 `defaults_json` 最佳实践覆盖、可见性控制（`server/core/catalog/validator.go` D40 校验器已就位，本 task 补 publish/defaults/visibility）
- [x] 3.4 测试：`go test ./server/core/registry/... ./server/core/catalog/...`（用 fixture 模块断言契约提取、默认值注入、可见性过滤）
- [ ] 3.5 脚本：在 `scripts/模块注册/` 产出批量注册原子模块的辅助脚本

## 04-团队归属与分层模型（D24 stack 模型可配置化）

> **Phase 策略**：Phase 1 hard-code 三层（global/middleware/application + per-component 粒度），不上 D24 可配置/多粒度；Phase 2 开放 D24 path_template 自定义 + StackGranularity 多策略；Phase 3 开放 D26 版本化迁移。`server/core/{tenancy,stackmodel}/` 空目录已就位。

- [x] 4.1 实现 `server/core/tenancy`：团队/项目组/bundle CRUD（**bundle 可选**，bundle_id NULL 表示无 bundle）、资源归属固定规则（RDS→DBA 等）
- [x] 4.2 Phase 1 实现固定三层 `server/core/stackmodel` seed（global/middleware/application），只暴露读取，不开放管理员改模板；Phase 2 再实现 Layer 规则集版本化引擎与 v1↔v2 diff viewer
- [x] 4.3 实现 `PathGenerator`（`server/core/stackmodel/pathgenerator`）：按 D29 layer-first Path Contract 输出 `repo_path + state_key + stack_id + terramate_tags_json`；模板变量 env/tenant/team/bundle/component/layer/custom_kv；**codegen MUST 调用此组件，MUST NOT 字符串拼接**
- [x] 4.4 实现 `StackGranularity` 评估器（`server/core/stackmodel/granularity`）：per-component（默认）/per-bundle/per-team/custom；读 `stack_grouping_rules` + catalog 项 stack_grouping 字段
- [x] 4.5 实现跨层依赖图（`server/core/stackmodel/dependency`，stack 间 depends-on，按 layer.depends_on 校验无环）
- [ ] 4.6 Phase 2 实现 **MigrationPlanner**（`server/core/stackmodel/migrator`）：输入 layer_rule_set 变更草案 → dry-run 对每个受影响 stack 重渲染 path 对比 → 输出 per-stack Tier 分类（1/2/3）+ 影响面报告 + rollback_token；UI 可视化 before/after path 树
- [ ] 4.7 Phase 3 才实现 **StateMover 半自动能力**（`server/core/stackmodel/statemover`）：默认 feature_flag=off；开启时必须双人审批 + state snapshot + `terraform plan -detailed-exitcode` exit 0；Phase 1/2 仅生成人工 SOP 和审计任务
- [ ] 4.8 实现 **QuiesceBatch**：迁移批次粒度冻结（不是 stack/team/全局三级），批次内 stack 工单/plan/apply 阻塞 + 漂移检测自动静默该批（非全局暂停），静默期写入 stacks.migration_status
- [ ] 4.9 实现 **StateBackup**：迁移前自动 state 快照（S3 versioning / OSS snapshot）+ rollback_token；按 team 灰度执行（爆炸半径=1 team）
- [x] 4.10 实现 **RollbackEngine**：sunset 窗口内支持逆向 state mv（vN→vN-1，含 path 反向 mv）；一键 revert stacks.layer_rule_set_version_id + state 恢复
- [x] 4.11 实现 **SunsetTracker**：Tier 3 stack 标 `deprecated_at` + `sunset_at`（默认+6mo），到期前提示 destroy+recreate，到期后旧版本 status=archived 拒绝新建；审计表 `layer_migrations`
- [x] 4.12 测试：`go test ./server/core/tenancy/... ./server/core/stackmodel/...`（路径模板渲染、bundle 可选、归属判定、依赖图拓扑、自定义层增删、StackGranularity 评估、整体版本化、per-stack Tier 分类、Tier 2 state mv + plan=0 校验 + 失败回滚、逆向 mv、CMDB 同步）

## 05-代码生成（D25 模块零侵入 + cardinality 调用方注入）

- [x] 5.1 实现 `server/core/codegen`：输入（表单值 + 模块契约[纯 scalar] + 默认值 + 依赖图）→ 输出（stack 目录树、`stack.tm.hcl`、`main.tf` 调模块、`backend.tf` 远程 state、跨层 `data` 注入）；**调用 PathGenerator 渲染路径**（不字符串拼接）；**module source 构造按 source_type 区分**（git 源=`git::url//path?ref=commit_sha`，registry 源=`ns/name/cloud`+version，详见 doc 09 §6.1）
- [x] 5.2 实现 `CardinalityInjector`：按 catalog 项 `cardinality`（single/list/map）在调用方注入——single=直接 module 调用、list=`count = N`、map=`for_each = tomap({...})`；per_instance 字段从 each.value 取，shared 字段直接注入；**模块 variables.tf 全 scalar，零侵入**
- [x] 5.3 catalog 项 CRUD 加 cardinality 配置字段（cardinality/instance_key/per_instance_fields/shared_fields）+ layer_logical_id + stack_grouping；表单渲染按 cardinality 动态（single=普通表单、list/map=实例清单动态表格）
- [x] 5.4 stack outputs.tf 自动聚合：cardinality=map 时生成 `output "x" { value = { for k,m in module.y : k => m.z } }`
- [x] 5.5 生成代码强制 `terraform fmt` 校验、禁止 local backend（对应 spec 07）
- [x] 5.6 测试：`go test ./server/core/codegen/...`（golden file：固定输入 → 固定目录树与文件内容；覆盖 single/list/map 三种 cardinality + bundle 有/无 + 自定义 layer；**用社区模块 fixture 验证零侵入**）

## 06-Terramate 适配器与编排引擎

- [x] 6.1 实现 `server/core/orchestrator` 工单状态机：`submitted → generating → planning → plan-ready → pending-approval → applying → reconciling → succeeded | failed-retryable | failed-terminal | waiting-manual | reconcile-pending | blocked-policy`；Phase 2 增加 `pending-admission`；每步持久化 `request_events` + 乐观锁 version
- [x] 6.2 串接流水线：codegen → `TerramateAdapter.RunPlan` → 审批/OPA → `TerramateAdapter.RunApplySavedPlan`（同一 `pinned_commit + plan_binary + sha256 + toolchain hash`）→ 资源回写
- [x] 6.3 接入 OPA 适配器：plan 后策略评估，deny 阻断 apply
- [x] 6.4 测试：`go test ./server/core/orchestrator/...`（状态机迁移、OPA 阻断、plan artifact TTL、apply 中断转 waiting-manual、reconcile-pending、幂等，用 fake terramate）

## 07-执行目录治理（workspace git）

- [x] 7.1 实现 `server/core/workspace`：基于 go-git 的工作仓库 clone/fetch、`git worktree` 分配、commit/push
- [x] 7.2 实现 checkout 租约（`workspace_checkouts`）与并发隔离（每工单独占 worktree + 分支锁）
- [x] 7.3 实现平台重启 reconcile：按 `pinned_commit` 重建 worktree、复活挂起工单；apply 中断不得自动重试，转 `waiting-manual`（对应 docs/10 §4）
- [x] 7.4 实现一致性对账任务：元数据 stacks ↔ 工作仓库目录 ↔ 远程 state key 三方校验
- [x] 7.5 测试：`go test ./server/core/workspace/...`（用内存 fake repo 验证 clone/worktree/重启恢复/对账）
- [ ] 7.6 脚本：在 `scripts/编排执行/` 产出 worktree 清理、对账触发、流水线手动触发脚本

## 08-状态后端与漂移检测

- [x] 8.1 实现 state backend 适配器默认实现（S3/MinIO + 锁），强制每 stack 独立 state key（key 由路径推导）
- [x] 8.2 实现 `server/cmd/drift-scheduler` + `server/core/drift`：调度器（分层时间窗 + 令牌桶限流）、worker（只读 plan + `terraform show -json` 解析差异）
- [x] 8.3 实现漂移事件 `drift.detected` 与同步策略执行（adopt-cloud / restore-desired，走工单留审批）（对应 docs/13）
- [x] 8.4 测试：`go test ./server/core/drift/...`（plan JSON 样本解析、限流不超上限、同步策略执行）
- [ ] 8.5 脚本：在 `scripts/状态同步/` 产出 state key 对账、漂移手动触发、同步策略执行辅助脚本

## 09-平台 API 与 RBAC 审批

- [x] 9.1 实现 `server/core/api`：`/api/v1` 下 catalog/requests/approvals/drift/modules/audit 端点 + OpenAPI 描述
- [x] 9.2 实现 `server/internal/auth`：OIDC/token 鉴权 + RBAC（`role_bindings` 评估，按 team/project/bundle/stack/layer × action）
- [x] 9.3 实现审批流（多级/串行/会签）与 `POST /requests` 同步建单 + 异步推进
- [x] 9.4 实现 `server/core/events` + `audit`：事件总线、Webhook 分发、append-only 审计日志
- [x] 9.5 测试：`go test ./server/core/api/... ./server/internal/auth/...`（端点契约、越权 403、审批流转、审计写入）

## 10-前端、e2e 与整体验证

- [x] 10.1 搭建 `frontend/`（React + 表单引擎，由 `form_schema_json` 声明式渲染），覆盖目录/申请/审批/漂移/历史视图
- [x] 10.2 在 `e2etests/`（新增）落端到端：表单提交 → 工单 → 生成代码 → 断言 stack 目录与 state key；漂移检测端到端
- [x] 10.3 全量验证：`make build` + `make test -race -short` 全绿（W14；make test-db 需 Docker 环境）/...`
- [x] 10.4 文档：README 状态更新 + docs/mvp-操作手册.md + 界内使用手册页（W14）

## 11-身份认证与组织同步（扩展，对应 D10+D10.1 / specs/09；依赖 02 元数据 + 09 RBAC）

- [x] 11.1 **Phase 1**：实现本地 identity / team / role_binding 管理 + bootstrap admin，平台不对接外部用户中心也可完整运行
- [x] 11.2 **Phase 1**：实现单 OIDC issuer + `claim_mapping` 登录（`server/internal/auth/oidc`），外部组只作为输入，最终权限仍由平台 RBAC 判定
- [x] 11.3 **Phase 1**：实现 RBAC 评估与审批人解析（team + role → identities），覆盖 Web/CLI/CI/CD/AI actor
- [ ] 11.4 **Phase 2**：实现 `DirectorySyncer` 抽象 + SCIM 2.0 / 飞书 / 钉钉 三适配器（增量事件 + 定时全量兜底）
- [ ] 11.5 **Phase 2**：实现组织 → 团队/角色映射引擎（`org_mappings` 规则评估，联动 RBAC），外部用户中心只作为 identity/org source
- [ ] 11.6 **Phase 2**：多源去重与主源、同步健康监控与告警
- [ ] 11.7 **Phase 3**：实现多 OIDC issuer 并存（D10.1）+ 登录页多 provider 按钮
- [ ] 11.8 **Phase 3**：实现 dex 可选桥接适配器与 CAS OIDC proxy 接入文档（平台代码仍只讲 OIDC）
- [ ] 11.9 测试：Phase 1 覆盖本地 identity/RBAC + 单 OIDC；Phase 2+ 增加 mock IdP / SCIM 推送 / 飞书回调
- [x] 11.10 脚本：`scripts/初始化/` 本地用户/团队/角色初始化；Phase 2+ 增加身份源装配与组织映射规则初始化

## 12-审批流程引擎（扩展，对应 D11/D21 / specs/10；依赖 09 API + 11 身份）

- [ ] 12.1 实现审批 DSL（YAML）解析与 `ApprovalEngine` 接口（Start/Decide/Status）
- [ ] 12.2 状态机执行：多级 / 会签 / 条件分支 / 超时升级 / 驳回回退；持久化 `approval_runs`、`approval_node_runs`
- [ ] 12.3 审批人动态解析（team + role → identities，联动身份同步）
- [ ] 12.4 **双门禁（D21）**：编排流水线两阶段挂起独立审批流——准入（pre-plan，OPA 自动放行低危）+ 执行确认（pre-apply，输入=plan 差异+成本+漂移校验）；plan/apply 解耦（plan 后销毁沙箱+持久化 plan 产物，apply 新沙箱通过 `TerramateAdapter.RunApplySavedPlan` 执行 `terramate run -- terraform apply "<plan>"` 不重 plan）；漂移护栏
- [ ] 12.5 前端审批流可视化（节点链 + 进度 + plan diff 展示，对接原型）
- [ ] 12.6 测试：`go test ./server/core/approval/...`（各 mode、超时升级、驳回、RBAC 路由、双门禁时序、plan 产物输入）
- [ ] 12.7 预留 Temporal 升级路径（DSL → workflow stub 编译），文档化切换方式

## 13-工具链版本与执行隔离（扩展，对应 D12/D13/D15/D20/D22 / specs/11；依赖 01 骨架 + 07 workspace）

- [ ] 13.1 worker 镜像构建 CI（terramate + tenv tf/tofu + provider mirror + OPA + Infracost），tag 与三层版本对齐
- [ ] 13.2 平台 terramate 多版本缓存 + exec 选版本 + 灰度（`TerramateAdapter` 扩展）
- [ ] 13.3 [tenv](https://github.com/tofuutils/tenv) 集成（per-stack `required_version` 解析）+ provider registry mirror 配置
- [ ] 13.4 实现 `server/core/executor`（`Executor` 接口 + 四模式实现：`ProcessExecutor` 节点预装工具链+cgroups+netns / `ContainerExecutor` 宿主 docker/podman / `K8sExecutor` Job/Pod / `RemoteNodeExecutor` SSH 节点池），统一契约（worktree 挂载、资源/网络限制、退出码、日志流式回传）；编排引擎与漂移检测均通过接口调用（D20）
- [ ] 13.5 实现 `server/core/executor/imagebuilder` + 可插拔 `BuildDriver`（docker/buildah/kaniko）+ `ImageRegistry` 适配器（Harbor/ACR/ECR/ACR/Docker Registry/内嵌本地/文件中转）：Web 保存工具链版本 → 渲染 Dockerfile → 异步构建（K8s 用 kaniko 无 daemon，进程用 buildah）→ tag → push → 灰度；process 模式不触发构建（D22）
- [ ] 13.6 实现 `server/core/installer`（process 模式按 Web 基线自动 reconcile 节点：mirror 下载→checksum→装+symlink+`toolchain_manifest`；离线手动投放兜底）
- [ ] 13.7 版本兼容校验三时机（注册/catalog/执行前 `validateCompatibility`，镜像解 manifest 或预装读 `toolchain_manifest`），不兼容阻断给可操作提示（D22）
- [ ] 13.8 测试：`go test ./server/core/executor/... ./server/core/executor/imagebuilder/... ./server/core/installer/...`（四模式契约一致、BuildDriver 三驱动、镜像构建 push、兼容校验阻断、installer reconcile）+ e2e（同一工单四模式退出码/日志一致；process 零镜像；k8s kaniko 构建；离线手动投放）
- [ ] 13.9 脚本：`scripts/初始化/` worker 镜像/mirror/registry 部署 + process 节点工具链预装；`scripts/编排执行/` 镜像灰度切换、executor 模式切换

## 14-存量导入（扩展，对应 D14 / specs/12；依赖 03 模块注册 + 06 编排 + 08 stack）

- [ ] 14.1 实现 import 向导后端（选模块 + 输入资源 ID → 生成声明式 `import` 块 + module 调用骨架）
- [ ] 14.2 容器内 `terraform apply`(import only) + `plan -generate-config-out`，落 state
- [ ] 14.3 plan 零变更强制校验 + 待 review 标记 + limited（不支持 import）/ sensitive（敏感字段）处理；默认进入 `managed-readonly`
- [ ] 14.4 批量 `for_each` 导入 + 逐台进度
- [ ] 14.5 前端 import 向导对接（原型已有，联调）
- [ ] 14.6 测试：`go test ./server/core/importer/...` + e2e（真实资源 import、不支持资源、敏感字段、批量）

## 15-扩展能力整体验证

- [ ] 15.1 全量验证：`make build` + `make test` + `go test ./server/...`（含 11-14 新包）
- [ ] 15.2 端到端联调：身份登录 → 提交申请 → 审批（DSL 多级）→ 容器执行（版本隔离）→ 漂移；存量 import 一条龙
- [ ] 15.3 更新 docs/AGENTS.md，纳入新能力与新 scripts

## 16-CICD 集成与审批门禁（扩展，对应 D16 / specs/13；依赖 09 API + 12 审批 + 11 身份）

- [ ] 16.1 支持 yaml 申请单入口：`POST /api/v1/requests` 接受 `application/yaml`，解析为工单，与表单等价
- [ ] 16.2 CI 上下文与幂等：`trigger.cicd`（pipeline/commit/artifact/form_hash）持久化 + `pipeline:commit:catalogItem:form_hash` 幂等键去重
- [ ] 16.3 gate API：`GET .../gate` 状态（区分 `approval_granted` 与 `apply_succeeded`）+ `POST .../subscribe` webhook 订阅
- [ ] 16.4 阻塞/回调双模 + gate 超时联动审批引擎 `on_timeout`
- [ ] 16.5 通用 CLI `aether gate`（request/wait/timeout，退出码 0/1/2）+ Jenkins/GitLab/Argo/Flux/GitHub Actions 适配器与示例；`aether-gate` 仅作为兼容 shim
- [ ] 16.6 测试：`go test ./server/core/cicd/...` + e2e（yaml 入口、幂等、轮询/回调、审批通过释放/驳回终止）
- [ ] 16.7 脚本：`scripts/编排执行/` 提供 `aether gate` 示例与各 CICD 流水线片段

## 17-平台 CLI 与 AI 原生扩展（扩展，对应 D17 / specs/14；依赖 09 API + 11 身份 + 12 审批）

- [ ] 17.1 实现 `server/internal/cli`（cobra 单二进制 `aether`）：auth/catalog/request/stack/drift/cost/approval/gate 子命令，复用 `server/core/api` service 层，支持 `--output {table|json|yaml|llm}`；D16 gate 以 `aether gate` 为权威入口，历史 `aether-gate` 仅作兼容 shim
- [ ] 17.2 实现 `server/internal/identity/aksk`：service account + AK/SK 签发、HMAC SigV4-like 签名校验、timestamp 防重放、双 AK 轮换、scope 限定、审计联动（actor=sa:xxx）
- [ ] 17.3 实现 `aether mcp serve`（`server/internal/mcp`）：把所有命令 + skills 暴露为 MCP tools，schema 自描述（基于 mark3labs/mcp-go 或自实现），支持 stdio 与 SSE
- [ ] 17.4 实现 `server/internal/skills`：YAML skill 解析（trigger/steps/output）、执行引擎（LLM 抽参 + CLI 编排 + 模板渲染）、平台内置 skill 集（new-rds / drift-explain / cost-estimate / bulk-import）
- [ ] 17.5 实现团队自定义 skill 注册与版本化（DB/git）、skill 可见性按 RBAC
- [ ] 17.6 实现 `aether ai` 自然语言入口（平台后端 LLM 意图路由 → 匹配 skill 或分解 CLI 步骤）
- [ ] 17.7 落实安全边界：LLM 生成的 yaml 走 OPA + 审批；高危（destroy/跨层依赖变更）强制人工审批；agent 操作全审计（含 skill 编排全链路）
- [ ] 17.8 测试：`go test ./server/internal/cli/... ./server/internal/identity/aksk/... ./server/internal/mcp/... ./server/internal/skills/...`（命令契约、签名校验、MCP tool schema、skill 编排、安全边界拦截）
- [ ] 17.9 e2e：agent（mock MCP client / Claude Code）走 skill 完成新 RDS 申请 + drift 解释；高危操作被强制人工审批拦截
- [ ] 17.10 脚本：`scripts/初始化/` service account 与 AK/SK 签发辅助；`scripts/编排执行/` MCP server 部署与 agent 接入示例

## 18-CMDB 与 FinOps（扩展，对应 D18 / specs/15；依赖 03 模块注册 + 06 编排 + 07 漂移 + 10 审批）

- [ ] 18.1 **Phase 1**：实现 `server/core/cmdb` resource ingester（apply 后从 state JSON 解析 upsert `resources`）、tag 归一化、CMDB 查询 API；ingester 失败进入 `reconcile-pending`，不回滚 apply
- [ ] 18.2 **Phase 1**：强制 tag 策略：codegen 自动注入平台 tag；catalog 注册校验含 tag；tag 缺失阻断注册
- [ ] 18.3 **Phase 1**：实现 Infracost 申请时估算与预算提示，只做 guardrail 展示和审批提示，不做账单核销
- [ ] 18.4 **Phase 1**：前端最小 CMDB 资源清单 + Run Health / Catalog Usage 所需资源索引；不做完整 FinOps 看板
- [ ] 18.5 **Phase 2**：实现云账单拉取 job（AWS CUR / 阿里云 / Azure 适配器），按 tag 归集 `cost_records`，用于月度核销与预算达成率
- [ ] 18.6 **Phase 2**：实现预算治理 `cost_budgets`：多级阈值告警 + 申请时预估超预算触发审批升级（联动 specs/10 条件分支）
- [ ] 18.7 **Phase 2**：实现 FinOps 看板（团队成本趋势 / 预算燃尽 / Top资源），外部成本平台仅作为导出/对账对象
- [ ] 18.8 **Phase 3**：实现孤儿资源检测：漂移引擎 + 云侧资源清单对比 CMDB，标 orphan + 持续成本估算
- [ ] 18.9 **Phase 3**：实现成本优化建议引擎：rightsize / release_orphan / reserved_instance / tag_missing，一键转申请单
- [ ] 18.10 测试：Phase 1 覆盖 ingester、tag 注入、Infracost 估算；Phase 2+ 增加账单归集、预算告警、孤儿检测、优化建议
- [ ] 18.11 e2e：Phase 1 为 apply → 资源入库 → Infracost 提示；Phase 2+ 扩展到账单归集 → 预算告警 → 优化建议转申请
- [ ] 18.12 脚本：`scripts/状态同步/` CMDB 对账；Phase 2+ 增加云账单拉取与预算配置

## 19-云账号与凭据管理（扩展，对应 D23 / specs/16；依赖 03 模块注册 + 06 编排 + 11 工具链/Executor + 18 FinOps）

- [ ] 19.1 实现 `server/core/cloudcreds`：云账号纳管（`cloud_accounts` CRUD + bootstrap 凭据 secret store 引用）
- [ ] 19.2 实现 `team_cloud_grants` 授权表 CRUD + RBAC（仅平台运维可授予）；申请页"目标云"过滤 API：`GET /requestable-cloud-accounts?team_id=X` + `GET /catalog?team_id&cloud_account_id` 按 grant 过滤
- [ ] 19.3 实现三层凭据模型：①bootstrap（每云账号 1 套，双人审批 + 周期轮换 + 全审计）②执行凭据（per-team/per-bundle，OIDC 优先无长存）③个人（仅 RBAC，**禁持执行凭据**——DB 校验无个人 ↔ cloud_credentials 关联）
- [ ] 19.4 实现 OIDC 联邦：平台作 Trusted Issuer（生成/暴露 JWKS）；Executor 执行时拿平台 token → 云 `AssumeRoleWithWebIdentity`/`AssumeRoleWithOIDC` 换 STS（aws/alicloud 适配器）；fallback 长 AK/SK 从 secret store 取
- [ ] 19.5 实现 `CredentialResolver`：按 `(team, cloud_account, catalog_item)` 解析 → 返回 env map；Executor.Run 前调用注入子进程/容器 env
- [ ] 19.6 codegen 占位符机制：敏感字段写 `__TM_SECRET_<NAME>__`（不写真值）；worktree/git 始终保持占位符；CI 跑 secret scanning 兜底
- [ ] 19.7 日志脱敏管道：AK 形态正则（AKIA*/LTAI*）+ 已知 secret SHA256 前缀匹配 → 替换 `***REDACTED-<hash>***`，覆盖 terraform/terramate/Executor/审计全链路
- [ ] 19.8 IAM 角色模板化：catalog 项声明 `required_permissions`；平台聚合生成 `iam_role_templates`；bootstrap 凭据在云内 provision 实际角色（alicloud RAM / aws IAM）+ 配 OIDC trust
- [ ] 19.9 OPA 二次校验：申请项 ↔ 团队执行角色权限匹配，不匹配阻断执行
- [ ] 19.10 凭据生命周期：扫描过期/将过期（< 7 天告警）；长存 90 天强制轮换；泄漏检测（secret scanning 扫日志/git）→ 强制轮换；bootstrap 双人审批
- [ ] 19.11 前端"云账号与凭据"管理页：云账号清单 + 团队授权矩阵 + 凭据列表（密文永不回显）+ OIDC/角色配置入口 + 申请页"目标云"下拉按 grant 过滤
- [ ] 19.12 测试：`go test ./server/core/cloudcreds/...`（grant 过滤、OIDC 路径、占位符填充、日志脱敏、角色权限聚合、轮换窗口）
- [ ] 19.13 e2e：注册云账号 → 授权 DBA 团队 → OIDC trust 配置 → DBA 申请 RDS → Executor 拿 STS 跑 plan/apply → 日志无明文凭据 → 业务 B 团队看不到该云账号
- [ ] 19.14 脚本：`scripts/初始化/` 云账号纳管 + bootstrap 凭据双人配置；`scripts/凭据轮换/` 周期轮换与泄漏紧急轮换

## 20-环境与租户管理（扩展，对应 D27 / specs/17；依赖 02 元数据 + 04 分层 + 16 云账号 + 18 FinOps）

- [ ] 20.1 实现 `server/core/envtenant/envmanager`：Environment CRUD（env_logical_id UNIQUE + stage 治理强度 + cloud_account_id + region + tag_namespace_json + network_topology）；UI 入"环境管理"顶级导航
- [ ] 20.2 实现 `server/core/envtenant/tenantmanager`：Tenant CRUD（默认初始化 platform-default，isolation_level ∈ {vpc-per-env, account-per-env}，拒绝非法值含 shared-vpc）；UI 入"租户管理"顶级导航
- [ ] 20.3 实现 `environment_tenant_bindings` CRUD + 校验：三元组 (env, tenant, layer_logical_id) UNIQUE；vpc_stack_id MUST 是 Global 层 stack + outputs 含 vpc_id/vswitch_ids；account-per-env 模式 override_cloud_account_id 必填且 ≠ env.cloud_account_id；layer_logical_id MUST 在 layer_logical_refs 存在（D26）
- [ ] 20.4 实现 `BindingResolver`：codegen Stage 4 查询入口，按 (env_id, tenant_id, layer_logical_id) 返回 vpc_id/subnet_ids/region/cloud_account_id；缺 binding 时返回结构化错误 `"binding_missing"` 触发工单 blocked-policy
- [ ] 20.5 扩展 `team_cloud_grants` 加 env_scope_json 字段 + 申请页"目标云+env+层"三维过滤 API；env_scope=[] 全 env；env_scope=["prod"] 限定 env_logical_id
- [ ] 20.6 PathGenerator 加 `${tenant}` 变量（默认 platform-default，零迁移）；layer.path_template 继续遵守 D29 layer-first（如 `application/${tenant}/${owning_team}/${component}-${env}`），不得回退到 tenant-first 模板
- [ ] 20.7 跨租户网络治理：Global 层独立 cen-<env> stack（CEN/VPC Peering/Transit Gateway 适配器化 D7）；路由策略走 catalog 项 + 审批（"corpA 申请访问 DBA 的 RDS"作为 cross-layer 依赖请求）
- [ ] 20.8 lifecycle：environments/tenants/bindings.status = active/frozen/deprecated；frozen 阻断新工单（409），deprecated 禁止新建 binding（存量走 D26 sunset）
- [ ] 20.9 前端：环境管理页（env 列表 + 5 步创建向导 + binding 矩阵 env×tenant×layer）；租户管理页（tenant 列表 + isolation_level 切换 + binding 关联视图）
- [ ] 20.10 测试：`go test ./server/core/envtenant/...`（三元组 UNIQUE 校验、vpc_stack outputs 校验、account-per-env override 校验、BindingResolver 查询、env_scope 过滤、freeze/deprecate lifecycle）
- [ ] 20.11 e2e：创建 env=prod + tenant=corp-a(vpc-per-env) + binding(prod,corp-a,Application → vpc-corpA-prod) → 业务申请 ECS 自动从 binding 解析 vpc_id → resolved_params_json.source=env_context
- [ ] 20.12 脚本：`scripts/初始化/` 默认 platform-default tenant 引导 + 首个 env 创建向导

## 21-标签分层与参数解析管道（扩展，对应 D28 / specs/18；依赖 03 catalog + 05 codegen + 17 tenancy + 20 env/tenant）

> **Phase 策略**：Phase 1 用简化 5 阶段合并（contract + defaults + governance + user + dependency），不上完整 9 阶段；Phase 2 完整 9 阶段 + provenance + S3-S9 治理类 + tie-breaker。tasks 21.1-21.16 描述的是 Phase 2 目标架构。

- [ ] 21.1 实现 `server/core/codegen/paramresolver`：9 阶段管道主循环（S1-S9），每阶段含 source 加载 + rank 覆盖 + 校验门
- [ ] 21.2 实现 S3 layer rule 注入（rank 2，治理硬规则）：从 layer_rule_set_versions（D26 pinned）读规则，强制注入如 encrypt_at_rest/allowed_regions；用户值违反 → 拒绝
- [ ] 21.3 实现 S4 环境上下文绑定（rank 6）：调 BindingResolver（20.4）拿 vpc_stack_id/subnet_ids/region，注入元变量（S7 用 vpc_stack_id 生成 remote_state）
- [ ] 21.4 实现 S5 tenant 上下文绑定（rank 5）：从 tenants.tag_namespace_json 拿 L3 tag 注入；tenant.kind=external 时校验不引用共享资源
- [ ] 21.5 实现 S6 team 策略（rank 3，治理类）：从 teams.policy_json 读 allowed_regions/cost_cap/mandatory_tags；**双阈值**：>2x cap=reject（安全阀）；1x~2x cap=标记 cost_overrun 透传 pre-apply 门（D21 成本升级审批）
- [ ] 21.6 实现 `server/core/codegen/tagmerger`：Tag 7 层合并（L1-L7）+ L1 永远赢 + L2-L6 后层覆盖前层 + L7 白名单约束（catalog.user_allowed_tag_keys_json）
- [ ] 21.7 实现 L1 强制注入（S9 平台常量）：platform-managed=true / platform-team / platform-bundle / platform-stack；用户尝试覆盖 silently ignore + user_overrides_blocked 记录
- [ ] 21.8 实现 `server/core/codegen/provenance`：ProvenanceWriter 写 requests.resolved_params_json，每变量含 {value, source, rank, overridden_from/rule_id/env_id/tenant_id/binding_id/user_attempted_override/user_attempted_value}；tags 字段含 layers_applied + user_overrides_blocked + layers_merged_summary
- [ ] 21.9 实现校验门：S1 必填 / S2 类型 / S3 layer rule 违反 / S4 binding 缺失 / S5 tenant 隔离 / **S6 成本超 2x cap 拒绝 + 1x~2x cap 标记透传** / S7 依赖不存在 / S8 类型/枚举/白名单 / S9 L1 tag 完整性
- [ ] 21.10 实现云厂商 tag 约束校验（S9 阶段）：per-provider adapter，alicloud（128 字符）/aws（含保留字前缀 aws:）/azure（特殊字符）→ 违规默认拒绝，运维显式开 sanitize 才软化
- [ ] 21.11 扩展 catalog_items：加 default_tags_json + user_allowed_tag_keys_json 字段；catalog 注册页表单加这两项配置
- [ ] 21.12 扩展 requests：加 env_id + tenant_id + resolved_params_json 字段；工单详情页加"参数来源溯源"面板（provenance 树形展示）
- [ ] 21.13 前端：catalog 注册表单加 default_tags_json / user_allowed_tag_keys_json；申请表单右侧实时展示 7 层 tag 合并预览 + provenance 面板
- [ ] 21.14 测试：`go test ./server/core/codegen/paramresolver/... ./server/core/codegen/tagmerger/... ./server/core/codegen/provenance/...`（9 阶段顺序、rank 优先级、L1 不可覆盖、L7 白名单拒绝、治理类 user_attempted_override 留痕、云 tag 约束校验、provenance 完整性）
- [ ] 21.15 e2e：① 用户填 storage=200 vs catalog default=100 → 最终 200 + provenance user_form ② layer rule 强制 encrypt=true vs 用户填 false → 最终 true + user_attempted_override=true ③ 用户 tag 白名单外被拒绝 ④ env context 自动注入 vpc_id + provenance source=env_context ⑤ 用户尝试 platform-managed=false silently ignored + 审计
- [ ] 21.16 脚本：`scripts/初始化/` 平台默认 tag_policies（platform scope，mandatory_keys=[platform-managed/team/bundle/stack]）+ catalog 默认白名单模板

## 22-安全加固（扩展，对应 D30；依赖 02 元数据 + 06 编排 + 09 API + 13 Executor + 19 云凭据）

- [ ] 22.1 Break-Glass emergency_mode：双人凭据（vault path `secret/aether-break-glass/{cloud_account}`，季轮换）→ 绕审批提交 emergency 工单 → Executor 全程录屏存对象存储 90 天 → 24h 内补审批回填（超时→incident+CISO 邮件）
- [ ] 22.2 State 敏感字段保护：state 后端 KMS CMK 加密；CMDB ingester strip `sensitive_field_blacklist` 字段（`*password*`/`*secret*`/`*private_key*`/`*certificate*`）；state download API 高权限 RBAC + 审计 + IP 白名单
- [ ] 22.3 Terramate CLI sha256 pin：CI 下载二进制后校验 `terramate_checksums.txt`，不匹配阻断+告警
- [ ] 22.4 IAM policy 聚合校验：catalog `required_permissions` 聚合后 OPA 二次校验（禁 `Action:*` / 禁 `Resource:*` / 禁通配 region / 禁 root），失败拒绝 catalog 注册
- [ ] 22.5 STS 缓存限制：OIDC STS token 仅活在单次 `Executor.Run` 进程内（env 注入，不落盘）；日志脱敏增 base64 解码扫描 + 已知 secret SHA256 前缀匹配
- [ ] 22.6 gitleaks CI：worktree commit 前跑 gitleaks scan，检测到 AK/SK 形态→阻断+触发 19.10 轮换 SOP
- [ ] 22.7 测试：`go test ./server/core/security/...`（break-glass 凭据验证+录屏+retroactive 超时、sensitive stripper 覆盖、OPA IAM 聚合校验规则、STS 不缓存断言）

## 23-商业级工作流（Phase 2+，对应 specs/20/21 + docs/07/13/16）

- [ ] 23.1 实现 PR-first 入口：监听 VCS PR/MR 事件，定位 changed stacks，触发 speculative plan
- [ ] 23.2 实现 PR plan summary：回写受影响 stack、资源变更、OPA/RunHook、成本估算和下一步动作
- [ ] 23.3 实现 apply requirements：branch protection、PR approval、平台审批、policy allow、plan artifact 未过期
- [ ] 23.4 实现受控评论命令：`tm plan` / `tm apply` / `tm unlock`，按评论 actor 做 RBAC 校验并审计
- [ ] 23.5 实现 Run Hooks：pre-plan/post-plan/pre-apply/post-apply，支持 fail-open/fail-closed/warn-only
- [ ] 23.6 接入至少一个安全扫描 hook（Checkov/tfsec/custom scanner）和一个 CMDB gate hook
- [ ] 23.7 Scheduled Runs 扩展：drift-plan、nightly-plan、maintenance-apply、stack-health-check
- [ ] 23.8 Environment Promotion：dev→staging→prod 参数 diff、binding diff、审批升级、目标 env plan 对比
- [ ] 23.9 测试：PR-first 与 form-first 统一进入 RequestLifecycle；hook deny 阻断 apply；promotion 不复制 state

## 24-平台产品化运营（Phase 1+，对应 docs/18/19 + specs/22）

- [ ] 24.1 实现 Run Health 看板：成功率、失败原因 TopN、plan/apply 耗时、waiting-manual 债务
- [ ] 24.2 实现 Approval Health 看板：审批等待、超时、升级、团队瓶颈
- [ ] 24.3 实现 Catalog Usage 看板：申请量、成功率、无人使用目录项、团队覆盖
- [ ] 24.4 实现 failed run reason 结构化归类：user_input/policy_denied/cloud_quota/cloud_api/toolchain/state_backend/platform_bug/manual_required
- [ ] 24.5 实现 catalog health checks：usage/reliability/governance/cost/version/ownership
- [ ] 24.6 实现 scorecard：catalog item 90+ 标记 golden path，低分项触发治理任务
- [ ] 24.7 输出月度运营报告：self-service ratio、ticket deflection、DORA/SPACE、reconcile debt

## 25-企业级证据链与运维演练（Phase 1+，对应 docs/20/21）

- [ ] 25.1 审计 HMAC chain：`prev_hash`、`entry_hash`、`signing_key_id`、`sealed_at`
- [ ] 25.2 合规证据包导出：request、actor、approval、policy、plan hash、apply run、CMDB、cost、audit chain
- [ ] 25.3 Break-glass 证据链：incident id、双人授权、录屏/命令记录、24h 补审批、postmortem
- [ ] 25.4 Runbook 执行记录：apply interrupted、state lock stuck、provider mirror down、OIDC JWKS expired、DB restore、executor lost、CMDB reconcile failed
- [ ] 25.5 DR drill：state restore、DB restore、break-glass、OIDC JWKS rotation、provider mirror outage
- [ ] 25.6 验收：每个 P0/P1 runbook 至少完成一次演练并写 `drill_results`

## 26-差异化创新保留（贯穿所有 Phase，对应 design §02c）

- [ ] 26.1 Terramate-native：PR-first、Scheduled Runs、drift、promotion 均使用 Terramate stack/tag/DAG 语义定位影响面
- [ ] 26.2 参数 provenance：审批页、AI 输出、失败解释和证据包都展示 `resolved_params_json`
- [ ] 26.3 存量 read-only：import 默认 `managed-readonly`，晋级 `managed-changeable` 前必须通过 owner/tag/drift/plan 验证
- [ ] 26.4 D26 迁移安全：StateMover 默认关闭，所有层规则变更先出迁移计划和影响面报告
- [ ] 26.5 AI 不绕过治理：MCP/skills/tm ai 共享 RBAC/OPA/approval/audit，禁止 AI actor 自审高危操作


## 27-W13 全方位 Review 与 TDD 修复（2026-08-29，测试驱动）

三路并行 review（架构合规 D1-D30 / 测试缺口 / 前端一致性）共产出 45 项发现，
以下按 TDD 流程（先写复现测试再修复）全部落地或排期。核心理念已固化到
openspec/config.yaml `rules.tdd`。

### 后端（已完成，全部带回归测试）

- [x] 27.1 B1 testdb：Docker 不可达时 t.Skipf（消除 Windows/CI 假红）
- [x] 27.2 B2 D21 恢复：RunApply 优先 apply 已审批 plan 文件；仅 "Saved plan
      is stale"（新 stack 首次 plan 写初始 state 抬 serial）回退一次原子
      plan+apply（`runner_apply_test.go` 3 用例）
- [x] 27.3 B3 SaveStateBackend err 遮蔽：UPDATE 分支内层 `:=` 丢弃 Scan 错误 →
      不存在的 id 静默清空全部默认后端 + "commit unexpectedly rollback"。
      修复 + `admin_statebackend_test.go` 3 用例
- [x] 27.4 B4 迁移补齐 approval_decisions.run_id（E2E 手工 ALTER 的固化），
      `022_approval_decisions_run_id.sql`；新增 `migration_dirs_sync_test.go`
      双迁移目录一致性守护（当场抓到 013 真实漂移）
- [x] 27.5 B5 幂等只作用于进行中+成功请求：`023_idempotency_active_only.sql`
      partial unique index + 读路径状态过滤（失败/终态可重新提交，
      `lifecycle_idempotency_test.go` 16 状态表驱动）
- [x] 27.6 B6 R1 去硬编码：formgen 隐藏集 = module_dependencies 声明的注入集
      （`formgen_injected_test.go`；未声明依赖的 vpc_id 必须用户可见）
- [x] 27.7 B7 R2：catalog defaults 调用方（发布者）显式值 verbatim 优先，
      模块名启发式只补缺（`ApplyDefaults` 第三参数）
- [x] 27.8 B8 D25 cardinality 全链路：handler 映射 proto 枚举 → service 校验
      持久化（map 需 instance_key）→ resolver 从表单 instances 组装
      `Instances` → codegen for_each（`resolver_instances_test.go`）
- [x] 27.9 B9 D28 溯源：generating 阶段持久化 `resolved_params_json`
      （ProvenanceSnapshot，`TestPipeline_GeneratingPersistsProvenance`）；
      Governance S9 平台标签注入 default_tags_json + managed-by
      （仅当契约声明 tags 变量，`resolver_governance_test.go`）
- [x] 27.10 B10 D24/D29：路径模板权威 = DB layer_rule_set_versions.layers_json
      （含 {{.tenant}} 段，租户隔离），硬编码仅作 fallback；RecordStack 同源
      并 pin layer_rule_set_version_id（D26）。`layers_json_test.go` 含双租户
      state_key 不碰撞断言

### 前端（已完成，vitest 基础 + 12 用例）

- [x] 27.11 F1 selectedUpstreamStacks 双向断链修复：前端剥 `__upstream_` 前缀
      经 proto 字段发送；后端 handler 合并进 form_values（resolver 读点）；
      必填依赖 0 候选时阻断提交并给出中文指引（`upstream.ts` + 测试）
- [x] 27.12 F2/F5 枚举映射：目录/模块/审批/迁移状态 numeric→key→中文标签
      （`enums.ts` + 测试）；已废弃/归档/封禁目录项禁用申请
- [x] 27.13 F3 契约 UI 修复：contractJson 从 ModuleVersion.variablesContractJson
      读取（原先读 Module 消息 → 永远为空、查看契约按钮永久禁用）
- [x] 27.14 F4 注册依赖声明 UI：Form.List（变量/层/模块/输出/必须）→
      registerModule dependencies 上送（原先 proto 字段从未发送）
- [x] 27.15 F6-F8 团队/目录名称替换 snowflake、时间本地化、失败重试按钮
      实装（failed_retryable → startPlan）、listStacks 失败显式 Alert（不再
      误报"暂无已部署资源"）、目录加载失败不再永久 spinner
- [x] 27.16 F10/F12/F14 admin 删除失败提示、凭据 modal 死按钮移除、env 选项
      补 dr（容灾）

### 已知缺口（排期，未在本轮）

- [ ] 27.17 admission gate（D21 pre-plan 双闸）管线不可达 —— 需要审批流
      trigger=admission 的管线分支（架构发现 #7）
- [ ] 27.18 D20 Executor 四模式抽象（core/executor 目前为空）—— 容器/进程
      双实现 + adapters_config 表（架构发现 #8）
- [ ] 27.19 D30 Terramate 二进制 sha256 pin（架构发现 #15）
- [ ] 27.20 stack.tm.hcl 缺 watch/name（D29 变更传播，架构发现 #9）
- [ ] 27.21 request_events fail() 记录的 to 状态与实际转移不符（#14）
- [ ] 27.22 平台 Destroy API（当前销毁靠 worktree 手动 terramate --reverse）

## 28-W14 MVP 收尾：GUI 端到端验收测试与操作手册（2026-08-30，TDD）

- [x] 28.1 迁移 022/023 应用到 dev DB（goose v22/v23，幂等索引 + run_id）
- [x] 28.2 前端生产构建 + go:embed 托管链路验证（新 bundle 由 server 直接服务）
- [x] 28.3 GUI 黑盒测试 T1-T7 全过：目录页（中文状态标签）、申请表单
      （RJSF 动态渲染 + 环境/团队下拉 + dr 选项）、提交落库、我的工单
      （名称/团队/本地化时间）、资源清单、审批中心（批准/拒绝）、
      模块仓库（依赖声明 UI + 已校验标签）、管理设置三 tab
- [x] 28.4 W14 P0（GUI 测试发现）：RJSF fallback schema 残留键（name/notes）
      随表单提交 → 渲染为模块不存在的参数 → plan 失败。双端 TDD 修复：
      前端 filterFormDataBySchema 裁剪 + 目录项切换重置表单；
      后端参数管道 S8 filterDeclared（契约未声明的键不进入 resolved）。
      4 个新测试；同载荷复现从 failed → pending_approval
- [x] 28.5 资源清单团队列 snowflake（前次补丁静默失败）+ 状态"未知"
      （proto 枚举字符串名）修复；目录页归属团队列同步修复
- [x] 28.6 docs/mvp-操作手册.md（九节验收指南）+ 界内"使用手册"页
      （/manual 路由 + 侧边栏入口）
- [x] 28.7 0.11 walking skeleton / 10.3 全量验证 / 10.4 文档 勾选完成
- [x] 28.8 `make build` + `go test -race -short ./...` 全绿

### 遗留（下一轮）

- [ ] 28.9 审批中心行补资源名/环境列（当前仅工单号+时间）
- [ ] 28.10 IAB webview 交互面在 reload 后退化（环境限制，重开标签恢复）——
      已知问题，不影响真实用户浏览器

## 29-W15 黄金路径表单与验收反馈修复（2026-08-30，TDD）

用户实测反馈：申请点击偶发无反应、详情页裸数据（snowflake/ISO 时间/
重复时间线）、表单参数过多违背黄金路径。

- [x] 29.1 后端 ListModules 补 VariablesContractJson（SQL 已取、proto 转换
      丢弃 → 模块契约/变量数 UI 永远空白）
- [x] 29.2 黄金路径表单（goldenForm.ts，8 测试）：**前端零业务数据** —
      所有字段/默认/必填来自后端 form_schema_json（variables.tf 提取）；
      删除前端 fallbackSchema（W14 泄漏源）；有真实默认值字段折叠为
      "高级选项（N 项已预填模块默认值）"，空串默认（模块 validation 常要求
      非空）留在主区引导填写；提交防呆（required 空值拦截）+ 空串丢弃
      （模块默认生效）
- [x] 29.3 工单详情：资源/团队显示名称（id→name 缓存）、时间本地化、
      时间线相邻去重 + 中文状态标签（已提交 → 代码生成 → 执行 Plan → …）
- [x] 29.5 审批中心补资源名 + 环境列
- [x] 29.6 GUI 闭环验证：黄金路径表单（10+ 字段 → 主区引导 + 折叠默认）
      → 填 cidr/name → 提交 → 工单 881997123506143232 → PENDING_APPROVAL

### 已知语义问题（记录）

- [ ] 29.7 部分模块（vpc）声明 `default=""` 却靠 validation 强制非空 ——
      契约自相矛盾。平台已按"空串默认=无可用默认"处理；长期应修模块
      variables.tf（去掉空默认）或提取器标注

## 30-W16 表单默认值回填（2026-08-30，TDD，业界最优解对齐）

用户要求：默认值必须回填可见，参考业界做法（Backstage scaffolder /
Spacelift stack 配置 / Terraform Cloud 工作区变量 —— 表单展示"生效基线"
而非空表单）。

- [x] 30.1 后端 `MergeDefaultsIntoSchema`（core/catalog，2 测试）：
      GetCatalogItem 返回的 form_schema_json 以 S1 模块默认（variables.tf
      提取，已在 schema properties.default）为底，S2 目录默认
      （defaults_json，发布时管理员配置）逐键覆盖 —— 前端拿到的即生效基线
- [x] 30.2 前端 `buildDefaultFormData`（goldenForm.ts，+2 测试）：打开表单
      即按分区回填（主区 + 模块默认参数面板），值全部来自后端 schema，
      前端零业务数据原则不变
- [x] 30.3 UX：默认参数面板**默认展开**（所见即所得）+ "恢复默认值"
      一键按钮；面板标题标注来源（variables.tf / 目录默认）
- [x] 30.4 GUI 验证：打开 VPC 申请 → create=true / enable_ipv6=true /
      nexthop_type=Instance / vpc_description 已填全部直接可见可编辑

## 31-W17 用户身份全流程实测 + 页面销毁 + 权限审计（2026-08-30）

以用户身份按手册走全流程，实测发现并修复 4 个缺陷，销毁平台化上线。

### 流程实测（GUI）

- [x] 31.1 申请（黄金路径表单回填）→ 审批中心（资源名/环境列）→ 批准 →
      apply SUCCEEDED → 阿里云真实 VPC（aether-golden-test）确认存在
- [x] 31.2 页面销毁：资源清单行 → 二次确认 → 云上按 ID 查询 0 残留
      （vpc/security-group/vswitch 三栈全清）

### 缺陷修复（每项先复现）

- [x] 31.3 **#1 僵尸审批单**：取消工单后审批单残留且不可关闭（批准/拒绝
      均 failed_precondition）。修复：ListPendingApprovals JOIN requests
      过滤非 pending_approval 状态
- [x] 31.4 **#2 审批状态列显示裸数字 "1"**：approvalRunStatusToKey 归一
- [x] 31.5 **#3 清单状态列永远"未知"**：ListStacks proto 构造漏设
      MigrationStatus（永远 0）→ migrationStatusToProto 映射
- [x] 31.6 **#4 RecordStack 静默失败（P0）**：W13 加 D26 列时 INSERT
      18 列 17 值 → 自那以后所有 apply 成功的 stack 都没进清单（用户
      "什么都没有"的根因）。修复占位符 + pipeline 记录错误不再吞 +
      DB 测试（testdb）钉死；手工恢复受影响行

### 销毁平台化（proto → 后端 → 前端）

- [x] 31.7 proto `DestroyStack`（buf 生成前后端）；后端：scratch worktree
      检出 main → RunDestroy（先 init 后 destroy，fake-adapter TDD 2 用例）
      → 凭据注入同 apply → 成功删除 stacks 行；前端清单行"销毁"按钮
      （Popconfirm 二次确认 + 危险色 + 下游依赖提示）

### 权限归属审计结论

| 控制点 | 状态 |
|---|---|
| 自审批防护 | ✅ 已实现（approver≠requester；OIDC 接入后强制） |
| 目录可见性 | ✅ 本次补上（visibility_json 非空时校验请求团队） |
| 云账号授权 | ✅ resolver 强制 team_cloud_grants（无授权无法取凭据，plan 失败） |
| 审批者角色 RBAC | ⚠️ role_bindings 'approve' 校验未实现（代码注释自知，依赖 OIDC 身份） |
| ListPendingApprovals 范围 | ⚠️ 返回全部（未按 approver 路由，注释自知） |
| DestroyStack 归属校验 | ⚠️ 未校验调用者归属 owner team（dev 无身份；Phase 2 OIDC 后补） |

### UX 发现（用户视角，已修/待办）

- [x] 空栈销毁秒成功（行为正确但无"0 资源"提示）→ 可接受
- [ ] 同路径重复申请会 UPDATE 既有 stack（语义合理但 UI 未提示"已存在同路径栈"）
- [ ] IAB webview 交互面数分钟后退化（环境问题，重开标签恢复，不影响真实浏览器）

## 32-W18 销毁高危治理：依赖阻断 + 仓库清理 + 类型确认（2026-08-30，TDD）

用户提出三个设计问题，全部落地或记录：

### 1. 下游依赖检测（已实现，TDD）

- [x] 32.1 DestroyStack 依赖闸门：按 module_dependencies 反查同 env 已部署
      下游栈，存在则 failed_precondition + 中文清单（"请先销毁：vswitch(dev)"）。
      实测：VPC 阻断 → 逆序销毁成功。DB 回归测试 ×2（testdb）
- [x] 32.2 前端销毁错误完整展示（duration 8s，含阻断清单）

### 2. 销毁后 Git 仓库处理（已实现，业界对齐）

- [x] 32.3 决策：**销毁即从编排仓库移除 stack 目录**（Spacelift/Atlantis
      惯例——死栈配置留在仓库会让 terramate 持续发现它、after 路径解析
      到幽灵目录）。RemoveStackDirFromMain：worktree → git rm → commit →
      push Gitea + 同步 bare。best-effort（失败记日志不回滚云销毁）。
      实测：Gitea main 提交 "destroy stack …"，global/ 仅剩 .gitkeep
      （顺带清理了 pre-B10 旧路径遗留目录）

### 3. 高危确认（分级实施）

- [x] 32.4 本轮：**输入组件名解锁**（GitHub 删除仓库同款模式）——红色
      Modal + 不可恢复警示 + 下游阻断说明 + 按钮禁用直到名称匹配
- [ ] 32.5 Phase 2：**管理员短信 OTP**（openspec 此前仅有 break-glass
      §22 双人凭据+录屏，无 SMS 规划，本条补上）：OIDC 身份落地后，
      DestroyStack 对 owner/admin 角色触发 notify 适配器
      （core/adapters/notify）发送 60s OTP；验证通过方可执行。
      参考：AWS 高危控制台操作短信、阿里云敏感操作二次验证
- [ ] 32.6 Phase 2：管理界面收敛——栈详情抽屉"危险区"卡片
      （销毁/状态锁/强制解锁集中管理，参考 TFC Workspace Settings→
      Delete、Spacelift Stack Settings→Danger Zone）；当前 MVP 保持
      资源清单行内入口

## 33-W19 界面企业化改版（2026-08-30）

用户反馈界面"不企业化、土"（尤其资源清单）。技术选型结论：表单引擎
（RJSF）绑定 antd，整体迁移 Mantine 风险大；采用 antd 生态的企业级
答案 —— **Ant Design Pro 组件体系**（阿里云控制台同款视觉）。

- [x] 33.1 App 壳升级 ProLayout：深色侧边栏（#111a2c，选中态品牌蓝）+
      顶部身份/团队区 + fixSiderbar；ConfigProvider 主题令牌
      （indigo #2f54eb 主色、radius 8、#f5f7fa 画布、zh_CN locale）
- [x] 33.2 资源清单页整体重设计：层区块卡片（图标+彩色圆点+计数胶囊+
      层说明），统一表格（组件色点、环境色 tag、团队名、状态、提交
      tooltip、dayjs 相对时间"3 小时前"）、右对齐幽灵销毁按钮、
      刷新按钮、企业级空态
- [x] 33.3 目录页统计卡升级：渐变强调首卡 + 分类彩色图标卡
      （响应式栅格 xs12/lg4）
- [x] 33.4 截图 + 视觉评审（模型打分 8/10：布局无硬伤、企业质感确认；
      改进建议记录：tag 配色区分度、顶部身份区信息架构）

### 后续打磨（记录）

- [ ] 33.5 分类 tag 配色区分度（计算/网络视觉接近）；分层列 tag 化
- [ ] 33.6 顶部身份区信息架构（身份+团队+Tag 三控件拥挤）
- [ ] 33.7 其余页（模块仓库/管理设置）对齐新视觉规范

## 34-W20 审美复审 + 官方页头体系（2026-08-30）

用户质询"真的很好吗"，要求搜索前端优化方案继续优化。截图评审发现
W19 遗留问题：顶栏身份区三控件拥挤且"未登录"观感矛盾、各页手写弱
页头（无标准 title/subTitle/extra 层级）、面包屑缺失、表格表头噪
声大。搜索确认官方推荐架构为 ProLayout（壳）→ **PageContainer**
（页头）→ 内容，遂按此补齐。

- [x] 34.1 全部 9 页接入 PageContainer：标准 title + subTitle +
      extra（刷新/状态标签）；我的工单 Tabs 迁移为 tabList 页签；
      工单详情页 onBack + 面包屑（我的工单/工单详情）+ 状态 Tag
      进页头 extra；弱化手写页头行全部移除
- [x] 34.2 顶栏身份区收敛：身份/团队双 Select 移入头像 Dropdown
      面板（附 Phase 2 OIDC 说明），顶栏仅剩头像 + 团队名文本，
      消除三控件拥挤与"未登录"矛盾观感
- [x] 34.3 主题令牌深化：系统字体栈（PingFang/微软雅黑回退）、
      Table 组件令牌（表头近白底 #fafbfc、次级表头色、隐藏表头分
      隔线、cellPadding 13）——数据密集型的"安静表格"
- [x] 34.4 验证：构建 + 24 测试通过；浏览器实测（截图/DOM）审批
      中心、我的工单（页签计数）、资源清单、目录/模块/管理/手册
      页头、工单详情（返回+面包屑+状态标签）、头像下拉面板
- [x] 34.5 记录：单级菜单不显示面包屑（与阿里云控制台一致），
      详情页保留显式面包屑

### 已知限制（记录）

- [ ] 34.6 IAB 自动化输入面会退化（点击不达页面），截图与 DOM
      验证可用 —— 环境问题，不影响应用
- [ ] 34.7 首屏 chunk 2.2MB（pro-components 全量引入），后续可
      按需拆包（manualChunks / 路由级代码分割）

## 35-W21 统一浅色主题（2026-08-30）

用户指出深色侧栏与浅色顶栏/内容区割裂（"左侧栏暗色都不协调"）。
W19 的 mix 布局（白顶栏 + 深蓝侧栏）形成断裂的 T 形视觉。按
web-gui-tester 技能方法论重整为统一浅色企业主题（Linear/Stripe/
antd Pro 默认风格）。

- [x] 35.1 侧栏改白底：选中项浅靛蓝胶囊（#eef2ff）+ 靛蓝文字/图
      标（#2f54eb），未选项 62% 黑，hover 3% 黑 + 靛蓝文字；细 分
      隔线 rgba(0,0,0,0.06)
- [x] 35.2 顶栏纯白 + fixedHeader；logo 云图标由白色改品牌靛蓝
      （浅底上不可见问题修复）
- [x] 35.3 画布 #f5f6f8 + colorBorderSecondary 细边框令牌；全局
      单一明度家族，消除明暗断层
- [x] 35.4 GUI 验证（web-gui-tester 纪律：截图证据 + DOM 计算
      样式交叉核验）：目录/清单/审批 三页截图存
      gui-test-screenshots/（t1-t3）；工单详情页截图通道退化，改
      DOM 核验（选中菜单 #eef2ff/#2f54eb、62% 黑菜单文字、返回
      按钮、页头标题）

## 36-W22 依赖治理：展示修复 + 注册建议 + 补声明（2026-08-30）

用户发现矛盾：模块仓库 ECS 显示"未声明跨模块依赖"，申请 ECS 却提示
"必须先申请上游资源"。查证：依赖全部存后端 module_dependencies 表
（注册时手动声明），申请表单经 ListUpstreamStacks 读表感知上游（当时
清单为空 → candidates=0 → 阻断提示，行为正确）；模块详情显示"未声
明"是 proto 展示缺口（ListModules/GetModule 从未返回依赖数据）。
设计梳理（对标 Spacelift attached stacks / Backstage scaffolder 显式
input 映射 / Terramate stack depends_on）：业界共识 = 显式声明 +
平台智能预填，不做全自动注入。据此实现：

- [x] 36.1 TDD 纯函数：SuggestDependencies（本模块变量 ↔ 已注册模
      块输出同名匹配，确定性排序，自引用/已声明跳过）+
      ValidateDependencyDeclarations（拒绝未知变量/自引用/未注册上
      游/不存在的输出键）—— 10 个用例全绿
- [x] 36.2 proto：RegisterModuleResponse.suggested_dependencies；
      新 RPC AddModuleDependencies（幂等追加，同名变量跳过）；
      buf generate 重出 Go/TS
- [x] 36.3 后端：ListModules/GetModule/Deprecate 回填当前版本
      dependencies（修复"未声明"展示 bug）；注册成功后计算建议返
      回；AddModuleDependencies 接入治理校验（E2E 探针曾插入
      vpc→vpc 自引用行——会让销毁闸门把栈自己当下游，已删除并加校
      验堵死）
- [x] 36.4 前端（零业务数据）：模块详情抽屉改读后端依赖（ECS 显示
      2 条真实依赖）；无依赖时显示"补充依赖声明"入口（幂等追加）；
      注册成功后弹出建议确认表（采纳才入库）
- [x] 36.5 E2E：API 实测 ListModules 返回 ecs 2 依赖 / sg 1 /
      vswitch 1 / vpc 0；自引用+未知变量提交被拒（中文报错）；
      GUI 抽屉验证（t6 截图）；脏数据已清理（表剩 4 行正确数据）

### 记录（Phase 2）

- [ ] 36.6 注册时手动声明区可预取建议（需注册前轻量 clone），
  当前设计为注册后确认，一次 clone 零额外开销
- [ ] 36.7 依赖拓扑可视化（audit-state-deps-sublayers 已有设想）

## 37-W23/24/25 手册级 GUI 验收 + 修复（2026-08-30）

按用户目标做全手册 GUI 测试（管理设置→注册→发布→申请→审批→apply→
销毁→云端同步）+ 接口审计。IAB 输入面多次退化（点击不达页面），
按 web-gui-tester 规则改为「API 驱动同一批 RPC + UI 展示验证」混合
模式，证据存 gui-test-screenshots/。

### 测试通过项

- [x] 37.1 P1 管理设置：Git 仓库 CRUD（新增校验/删除确认/DB 对齐
      4↔4→3↔3）、云账号新增校验（4 必填拦截）、后端三区渲染与 API
      完全一致（此前"tm-state 不一致"为视觉模型误读 Bucket 列）
- [x] 37.2 P2 版本自动拉取（W23）：GitProvider.ListRefs（TDD：本地
      file:// 仓库含分支/tag 用例）→ ListGitRefs RPC（实测 Gitea
      返回 main+v1.0.0）→ 注册表单版本 Select（⑂ 分支/🏷 标签）
- [x] 37.3 P2 重注册语义（W24）：ModuleRepo.RegisterOrBumpVersion
      ——同名同源新版本=升版（is_current 切换，实测 vpc HEAD→main）、
      同版本重复=友好中文报错（替换原 raw SQL 23505）；DB 容器测试
      因本机无 Docker 跳过（CI 覆盖），以真实 PG 活体验证替代
- [x] 37.4 P2/P3：nat-gateway 注册→后端同名匹配建议弹窗（vpc_id/
      vswitch_id 两条）→采纳入库→发布到目录（网络分类）全流程；
      vpc 模块依赖展示（2 条真实数据）
- [x] 37.5 P4 真实云链路：VPC→VSwitch→SecurityGroup 三单全绿
      （plan→审批→apply 成功，terraform 输出 Resources destroyed/
      created，remote_state 跨层注入工作正常）；清单页展示 Stack
- [x] 37.6 P5 销毁：依赖闸门（VPC 销毁被阻断并列出 sg+vswitch）→
      逆向销毁 sg→vswitch→vpc（Destroy complete）→库存归零（0 栈）
- [x] 37.7 P6 错误工单：失败工单详情（状态标签/步骤条/时间线/重试
      按钮修复）显示正确；ECS 两次失败（①instance_type 含连字符被
      模块校验拒 ②apply 阶段云侧失败，根因见 #8）作为错误样本

### 发现并修复（本轮）

- [x] #6 (P1) 黄金路径回归：默认参数折叠面板默认展开 → 12 字段全
      铺开（提交键 1741px）。修复：默认收起（W25）
- [x] #9 (P1) apply/plan 失败根因丢失：eventLogger 丢弃 contextMap
      的 error，request_events 只有 "from -> to"。修复：message 携
      带 cause 尾部 400 字符（接口签名贯穿 EventRecorder/repo）
- [x] #10 (P1) statusToKey 只认数字枚举：Connect-JSON 发字符串
      "REQUEST_STATUS_FAILED_RETRYABLE" → 重试按钮/错误步骤失效。
      修复：REQUEST_STATUS_ 前缀归一化
- [x] #4 (P0) 重注册 raw SQL 23505 → 升版语义（见 37.3）

### 发现记录（未修）

- [ ] #5 发布弹窗分类/分层预填不智能（按模块路径/名称推断）
- [ ] #7 可选空默认变量（ipv6_cidr_block 等"留空=自动"）占主参数
      区；需模块仓库给真实默认或按 required 归组
- [ ] #8 apply 失败日志截断：terramate stderr 的诊断体（with 与
      Error 行之间）在日志中丢失，root cause 不可见（37.9 已让事件
      携带尾部，后续应保存 apply 输出 artifact）
- [ ] #11 ECS apply 云侧失败根因待查（余额/库存/配额？下次重试将
      由 #9 修复直接显示根因）
- [ ] 云账号行缺"测试连接"入口（TestCredential 已在后端凭据管理用）
- [ ] 接口审计 9/52 前端未直调：CreateCredential(隐式建)/EvaluateGate
      (内部)/GetApprovalRun(增强) 合理保留；DeprecateCatalogItem/
      UpdateCatalogItem/DeprecateModule 缺 UI 入口（Phase 2）；
      ListAvailableStacks+ListModuleDependencies 与
      ListUpstreamStacks 重复（裁剪候选）；
      ListRequestableCloudAccounts 应接管申请表单云账号下拉（D23）

## 38-W26/27 ECS 根因闭环 + 接口快胜（2026-08-31）

核验反馈续做：ECS 重试读根因、页面销毁、接口快胜、Diff 截图。

### ECS 根因链（三次重试，根因逐层暴露）

- [x] #12 (P0) 重试按钮空转：Execute 的 default 分支对
      failed_retryable 无操作且无人先做 Retry 转移。修复：Pipeline.Retry
      （状态机 RetryEvent → generating）+ StartPlan handler 前置调用；
      实测重试后完整重跑 plan→审批→apply
- [x] 根因 ① InvalidImageId.NotFound：镜像别名过期（手写 RPC 签名直查
      DescribeImages 拿到当前 debian_12_15_...20260811.vhd）
- [x] 根因 ② InvalidResourceType.NotSupported：ecs.g7a.large 在
      cn-hangzhou-h 无售；DescribeZones 查该 zone 可售无连字符型号
      c7h/r7h → 又遇 OperationDenied（账户无购买授权）
- [x] 根因 ③ ecs.u1.* 被 ECS 模块 instance_type 正则拒（拒绝带点/连
      字符族名 = 排除全部经济型 u1/e 系列）——模块仓库问题（同 29.7）
- **判定：非账户余额**；是 zone 型号授权 + 模块校验过严的组合。
      ECS 未能创建（非平台缺陷）；链路至 apply 前全部验证通过
- [x] 日志截断修复闭环：runner headTail(900,600)（保留诊断头）+
      events tailRunes 1600——根因已完整出现在 request_events 与工单详情

### 接口快胜

- [x] W26 EntitlementService.ListRequestableCloudAccounts：proto 加
      team_id → 新 handler（team_cloud_grants.enabled JOIN
      cloud_accounts.status）→ 挂载全拦截链 → 前端申请表单云账号下拉
      切换为团队维度（Form.useWatch teamId 联动，无授权显示
      "当前团队无可用云账号"）。实测 team1→alicloud-prod、team999→空
- [x] W27 裁剪：ListAvailableStacks + ListModuleDependencies 从
      catalog 契约删除（无实现/无调用，与 ListUpstreamStacks 重复）

### 其他

- [x] Plan Diff 界面展示截图验证（t8：成功工单摘要头 + 2 to add）
- [x] 上游链重建 vpc2/vsw2/sg2 三单全绿 + 逆向三销 + 库存归零
- [ ] 表单云账号下拉的 GUI 点选联动因 IAB 输入退化未截图（后端
      live-proven + 前端构建通过）

## 39-W29 零上下文手册走查 + 服务端硬化（2026-08-31）

用户要求：测试必须由"没有上下文、只拿手册"的 agent 执行才准确。
spawn 零上下文 general-purpose agent（仅手册 + API 调用说明作为替代
手），完整走查 §0-§9 并实测 VPC 全链（申请 16.8s→审批 apply 12s→
清单→销毁 23.9s→零残留）。报告 12 项手册缺口 + 10 项平台摩擦，
其中 6 项为有上下文者从未踩到的盲区。本轮修复 4 项高价值项：

- [x] C1 伪造 ID 裸 SQL：CreateRequest 前置校验目录/团队存在性
      （CATALOG_ITEM_NOT_FOUND 400 / 团队不存在 400）。修复中挖出
      并修掉 `''::jsonb` 非法字面量（空串不是合法 JSON——曾导致
      合法目录也被误判 404）
- [x] B4 空表单跑 22 秒 plan 才失败：服务端黄金表单校验（无默认值
      字段必填；描述含"留空/为空"视为可空——模块仓库双措辞约定）。
      实测空表单 86ms 被拒，仅列真正必填的 vpc_cidr/vpc_name
- [x] C9 失败事件重复行：fail() 先记因再 advance() 又记一行——新增
      advanceWithCause 单次记录
- [x] C6 幂等重放挡死重建：terminal+栈已销毁时放行新建（shouldReplay
      判定 + 释放旧 idempotency key 墓碑值 'stale-{id}'，列 NOT NULL
      不能置空）。实测：建→重放同 ID→毁→重建得新工单→取消清理，
      库存归零
- [x] 手册补齐 5 处：自审批 403 规则（§4 置顶警告）、身份头/环境 ID/
      幂等行为（§8）、云账号下拉为预选展示（§3.1）、取消工单路径
      （§5）、服务端必填拦截（§3.1）
- [x] 全测试 35 包绿

### 零上下文走查其余发现（记录，未修）

- [ ] B10 resolved_params_json 未回填（D28 溯源承诺未兑现）
- [ ] C2 错误信息泄露服务器内部路径（E:\、terraform.exe 路径）
- [ ] C5 DestroyStack API 无二次确认语义（confirm_component/token）
- [ ] C8 CreateRequest/审批/销毁同步长请求（17-24s）应异步化
- [ ] C4 云账号重名无法区分（应展示 accountId）
- [ ] C10 空列表序列化不一致（proto3 默认行为，客户端兼容即可）
- [ ] contracts/identity 空目录（身份契约占位未填）

## 40-W30 零上下文发现清零（第二轮）（2026-08-31）

§39 遗留 7 项，本轮修复 5 项：

- [x] B10 resolved_params_json：数据一直在库（agent 那单 285 字节），
      仅 proto 未映射——dbRequestToProto 补映射，实测审批侧可见
      defaults/form_values/governance 溯源
- [x] C2 路径泄露：事件消息两遍脱敏（盘符路径 + 残余反斜杠段 → 末段
      文件名），服务器日志保留原文；TDD 用例（含空格路径）
- [x] C5 销毁 API 确认语义：DestroyStack.confirm_component（须等于组件
      名，缺失/不符 400 拒绝）；UI 输入组件名弹窗现作为 API token 传递；
      手册 §7 补 API 等价物说明
- [x] C4 账号可区分：entitlement 返回 accountId（修 pgx COALESCE 列名
      映射 bug），申请表单账号标签显示 `名称 · 云账号ID`；实测
      alicloud-prod | aliyun-main
- [x] C8 手册补接口超时提示（同步长请求 ≥90s）；identity 空目录补
      README 占位（X-Aether-User MVP 约定 + Phase 2 OIDC）

### 仍未修（记录）

- [ ] C8 异步化本体（D20 Executor Phase 2）
- [ ] C10 proto3 空列表序列化（客户端兼容即可）

## 41-W31 第二轮零上下文回归 + 阻塞清障（2026-08-31）

第二轮零上下文 agent（带 R1-R7 回归清单）跑走查：R1/R2/R6 确认修复；
主链路被**环境故障**阻塞——服务进程 PATH 丢失 git（重启命令单引号
导致 $PATH 未展开的人为运维错误），已用双引号重启并加 git 路径。

本轮修复（agent 新发现）：

- [x] R3 脱敏尾冒号漏洞：git 错误文本格式 "E:\repo:" 带尾冒号，
      basename 守卫直接原样返回——TrimRight 分隔符后再取末段；
      回归用例覆盖
- [x] R5 404 文案：销毁不存在栈从英文 ORM 原文改中文
      （资源栈 X 不存在或已销毁，reason=REQUEST_NOT_FOUND）
- [x] R1 语义对齐：团队不存在分支 reason 从 INTERNAL_ERROR 改
      SCHEMA_INVALID（与 invalid_argument 匹配）
- [x] C4 收尾：存量重名账号改名 legacy-bootstrap-ak
      （历史迁移账号（勿用）），entitled 列表不再重名
- [x] git PATH 写入启动命令（运维修正）

### 第二轮新发现（记录）

- [ ] 管理面匿名可读：无 X-Aether-User 头可 ListTeams/
      ListCloudAccounts 返回 200（前端已带头发送；RBAC 匿名策略
      属 OIDC/RBAC Phase 2，前端身份头已就绪）
- [ ] GetApprovalRun 404 英文 + reason 复用 REQUEST_NOT_FOUND
- [ ] 历史失败工单（修复前）事件 message 为空——不可追溯，仅记录
- [ ] 手册 §1.3 MinIO encrypt 描述与配置面不一致（运行时注入 skip
      参数，界面不可见）——手册需注明"运行时行为"

## 42-W31 第三轮零上下文（动态用例）全绿（2026-08-31）

第三轮零上下文 agent 补测上轮被阻塞的动态用例 D1-D5 **全部通过**：

- [x] D1 VPC 真实云全链：提交 21s→自审批 403→审批 11s→apply 12s→
      清单→销毁 28s（destroy plan 含真实云资源 ID
      vpc-bp1q4e8czpz4ztftlze3d）→归零；全程 1m49s
- [x] D2 销毁确认三态：缺失/错误 confirm_component 均 400 且栈未误删，
      正确值销毁成功
- [x] D3 幂等双验证：进行中/成功重放同工单号；销毁后重发新建工单
      （随后取消），行为与手册 §8 一致
- [x] D4 resolved_params_json 非空（component/cardinality/
      form_values/dependencies 结构可审计）
- [x] D5 失败根因：not-a-cidr 15s 内 plan 失败，时间线完整保留
      terraform 校验错误（含中文规则文案），零本机路径泄露，
      零重复事件行

W32 尾巴清理（agent 两处小发现）：GetArtifact 不再回传本机 worktree
路径；resolved_params_json proto 注释对齐实际结构（细粒度 per-var
溯源标注 Phase 2）。

三轮零上下文累计：27 项发现 → 修复 20 项，其余 7 项均为已排期
Phase 2（RBAC 匿名策略/异步化/proto3 序列化等）。

## 43-MVP 收口：缺陷清零 + 资源可见性 + 全链路一对一验证（2026-12-19，TDD）

用户指令（2026-12-19）：顺序为 ①先把最小 MVP 修完并完成一对一全链路测试
→ ②再评估抽象 / 配置 / 接口隔离的调整 → ③最后做前端重新设计（换 UI 库）。
本节只做 ①。多 Agent 并行：各自独立工作树与分支（`mvp/*`），测试通过后
汇合到 `feat/w5-integration`。每项修复先写失败测试（TDD，见 config.yaml
rules.tdd）。

**MVP 验收清单**（取代"主链路跑通"作为完成标准；2026-12-19 与维护者确认）：

| # | 验收项 | 判定方式 |
|---|---|---|
| M1 | 模块库够用：5 个已注册模块（vpc / vswitch / security-group / ecs / nat-gateway）各自走通 申请→审批→apply→销毁，真实云上成功 | 阿里云实际创建与销毁；执行仓库 apply / destroy 提交 |
| M2 | 看得懂：申请表单只让用户决定必须由用户决定的字段；上游依赖从已部署资源中选择，不手填 ID | 零上下文 agent 按手册走查 |
| M3 | 看得到：申请后能看进度、看结果、看资源（输出值、资源清单、关联工单与 commit） | 界面核对与接口数据一致 |
| M4 | 一对一链路：手册每个功能点逐一验证通过（管理设置各功能点 / 注册 / 发布 / 申请 / 审批 / 详情 / 清单 / 销毁） | 零上下文 agent + 手册，逐项记录 |
| M5 | 缺陷清零：W30–W32 两轴 review 的属实发现全部修复，且修复带测试 | 逐条对应本节 43.1 |

> 说明：身份认证（OIDC）、RBAC、容器化执行器、审批 DSL 按设计属 Phase 2，
> 不在本节范围；抽象与接口隔离的调整在 ② 评估后另行立项。

### 43.1 缺陷清零（两轴 review 属实发现）

- [ ] 43.1.1 (P1) 注册路径的依赖声明接入 `ValidateDependencyDeclarations`；
      持久化依赖失败不再静默吞掉
- [ ] 43.1.2 (S9/S10) 同版本重复注册保留 sentinel 链并映射为正确的业务码
      与传输码；registry 的参数 / 校验错误改用 SCHEMA_INVALID
- [ ] 43.1.3 (P2) 同步接口返回给客户端的错误消息做路径脱敏（服务端日志
      保留原文）
- [ ] 43.1.4 (P2) 注册表单版本字段恢复可手动输入（commit SHA / 拉取失败时
      的分支名）
- [ ] 43.1.5 (P2) 契约注释变更后重跑 `buf generate`，生成物与契约同步
- [ ] 43.1.6 (S4) `NewEntitlementHandler` 进 ProviderSet；(S5) 前端源码去
      内网 IP；(S11) 源码注释里的回车字节；(S12) 两处被截断的文档注释；
      (S14) Go 注释去中文；(规格轴) `DeprecateModule` 不再吞掉加载依赖的错误
- [ ] 43.1.7 (S3) 为无测试的修复补测试：`Pipeline.Retry`、`shouldReplay`、
      黄金表单必填校验、`statusToKey`；(S13) 新增纯函数测试改表驱动 +
      `t.Run` + testify
- [ ] 43.1.8 (S1) 契约裁剪后规格漂移：change 内契约文档对齐现状；主线
      specs 的同步待维护者发起 `/opsx:sync`

### 43.2 申请语义补洞

- [ ] 43.2.1 同团队、同环境、同目录项已有资源栈或进行中工单时，再次申请
      被拒绝并给出明确指引（幂等重放仍优先放行）

### 43.3 资源可见性（提案"回写资源信息"的落地）

- [ ] 43.3.1 apply 成功后采集 Terraform 输出与资源清单并入库（迁移 + 仓储
      + 管线；采集失败不改变 apply 结果，记事件）
- [ ] 43.3.2 `ListStacks` 返回输出与资源；资源清单增加详情抽屉（输出值、
      资源清单、关联工单与 commit、上下游依赖）
- [ ] 43.3.3 申请表单的上游依赖字段改为从已部署的上游资源输出中选择

### 43.4 模块库与全链路一对一验证

- [ ] 43.4.1 ECS 模块 `instance_type` 校验修正与可用的规格 / 镜像默认值；
      nat-gateway 链路打通
- [ ] 43.4.2 五个模块 × （申请 → 审批 → apply → 清单可见 → 销毁）真实云
      一对一验证，测试后零残留
- [ ] 43.4.3 管理设置每个功能点一对一验证（零上下文 agent + 手册）
- [ ] 43.4.4 操作手册对齐新行为

### 43.5 收口

- [ ] 43.5.1 两轴 code-review（规范轴 / 规格轴）并修复属实发现
- [ ] 43.5.2 `make build` / `make test` / `make lint` 全绿；前端内嵌产物
      重建并提交
