# w5-admin-credentials

## Why

当前 Admin 设置是一个"杂物间"——每个 tab 独立造了一套**不互通的凭据幻觉**，没有一个**单一真相源**：

| 现状 | 后果 |
|---|---|
| State 后端有"默认凭证"和"添加后端"两个互相矛盾的面板 | 用户填的 AK/SK 经服务端校验后被**静默丢弃**；"添加后端"卡纯前端展示，永不落库 |
| Git 凭证规则存**浏览器 localStorage** | 换浏览器/换机器就丢；Admin 配的"全局"凭据在模块注册页根本读不到 |
| 执行仓库（infra-repo）收 Gitea 地址但 `workspaces` 表**没有 token 列**，注释说"用 env `AETHER_GITEA_TOKEN`" | Admin 改了仓库地址 → 立刻 401，token 卡在 env 里改不动 |
| 模块注册 git 源**纯手敲**、token **纯手敲**或走 localStorage fallback | 没法选 Admin 配过的私有源；重复粘贴 token；不能记忆"用过哪些源" |
| Admin REST 走 gin 中间件链，**无 auth / 无 RBAC / 无 audit** | 任何能访问 /admin/ 的人都能改 State 后端，安全裸奔 |
| 全局 `os.Setenv("GIT_TOKEN", ...)` 做注入 | race-prone（并发请求互相覆盖），多个模块仓库无法并存 |

**根因诊断**：doc 06 §4a 早已设计了一个**统一 `credentials` 表**（`kind ∈ {cloud, git, registry}`）作为凭据真相源，但被标注为 "Phase 2" 一直未落地，于是 MVP 长出了一堆互相矛盾的假实现。

本次变更把 doc 06 §4a 从"设计提案"提升为 **MVP 已落地**，并按 Apple HIG（Clarity / Delegation / Feedback）端到端重写 Admin 界面与模块注册联动，确保**每一个前端表单都调用真实接口、每一次保存都落库、每一个需要凭据的入口都从统一凭据中心委派**。

## What Changes

**影响层级**：平台层（Admin 配置面 + 凭据中心 + 数据库 schema + RBAC 接入）。**兼容性**：旧 localStorage 数据不自动迁移（用户需在 Admin 重新录入一次，文档说明）；旧 `state_backends` 默认行保留并兼容（credential_id=NULL 时仍走 oidc）。

### 新增（ADDED）

- **统一凭据中心（`credentials` 表 + AES-GCM SecretStore）**：一切"平台如何访问外部系统"的密钥（git token / state AK/SK）的唯一录入点。密文 AES-256-GCM 落 DB（密钥 `AETHER_SECRET_KEY`），明文永不外泄；Phase 2 平滑迁 Vault（secret_ref 列预留）。
- **新 `module_sources` 表**：模块源仓库预设（git_url + 默认分支 + 关联 git 凭据 + is_default），让模块注册页能下拉选择，告别手敲 URL。
- **Admin Connect-RPC API（`AdminService`，12 RPC）**：凭据 CRUD + 测试、State 后端 CRUD、模块源 CRUD、infra-repo 保存、团队 CRUD。复用现有 `ConnectAuth / ConnectRBAC / ConnectAudit / ConnectRateLimit` 拦截器链（admin REST 之前完全绕过这些）。
- **`GoGitProvider.Clone(ctx, url, ref, dest, *CloneAuth)` 注入路径**：根据 `modules.git_credential_id` / `module_sources.credential_id` / `workspaces.credential_id` 解析明文，传 `CloneAuth` 给 Clone；彻底删除 `os.Setenv("GIT_TOKEN")` 全局可变状态。
- **Admin UI 重写为两个 Tab**：凭据（Git | State 两类）+ 后端（State 后端 / 执行仓库 / 模块源仓库，全部引用凭据）。遵循 Delegation：所有需要凭据的入口只做下拉选择，密钥永远只在凭据中心一处录入。
- **Teams 真接口**：修复当前"创建团队"假实现（只改本地 state）→ `CreateTeam / ListTeams` RPC，同时修复 ModulesPage/PublishCatalogItem 的 hardcoded 团队下拉。

### 修改（MODIFIED）

- `state_backends` + `credential_id` 列（aksk 必填，oidc/anonymous 禁用）
- `workspaces` + `credential_id` 列（infra-repo 加凭据）
- `modules` + `git_credential_id` 列（落地 doc 06 §4a + doc 09 §6.1，NULL=公开仓库）
- spec/16 §4a：从"W2 提案"提升为"MVP 已落地（AES-GCM fallback，Phase 2 接 Vault）"

### 移除（REMOVED）

- `server/api/http/admin.go`（旧 gin REST）+ `server/internal/server/server.go` 里 `/admin/` gin 挂载
- 前端 `resolveGitTokenForURL` + localStorage `aether_git_credentials` + `pendingGitToken` 模块变量 + `x-git-token` 头传输分支
- 前端 AdminPage 的 Provider 配置 / 执行配置 Tab（纯展示态，本轮移除，doc 21 登记 TD-004）
- 旧 `os.Setenv("GIT_TOKEN")` env 注入路径（race-prone）

## Capabilities

### Modified Capabilities

- `cloud-credentials`（→ `specs/16-云账号与凭据管理.md` MODIFIED）：§4a 统一 `credentials` 表落地（MVP 用 AES-GCM 内嵌 SecretStore，Phase 2 接 Vault）；git/state 凭据注入路径从 env var 改 `CloneAuth` 参数。

### New Capabilities

- `admin-credentials`（→ `specs/21-管理凭据中心.md` ADDED）：凭据 CRUD + AES-GCM 加密 + 测试连接 + 不外泄明文契约。
- `admin-backends`（→ `specs/22-管理后端配置.md` ADDED）：State 后端 / 执行仓库 / 模块源仓库的统一管理，所有入口引用凭据中心。

## Impact

- **Affected Layers**: 平台层（Admin / 凭据 / 数据库 schema / RBAC）
- **Affected Docs**: docs/06 §4a（W2→MVP）、docs/09 §6.1（env→CloneAuth）、docs/04 §2（新增 credentials / module_sources 表）、docs/21 §1a（TD-004/005）
- **Affected Specs**: spec/16 MODIFIED + spec/21 ADDED + spec/22 ADDED
- **Affected Code**: 新增 `server/core/secrets/`、`server/api/connect/admin.go`、`server/data/repo/credentials.go`；改造 `server/core/adapters/git/`、`server/core/registry/`、`server/core/workspace/`、`server/api/connect/registry.go`；删除 `server/api/http/admin.go` + gin /admin 挂载；前端重写 `web/src/pages/AdminPage.tsx` + `web/src/pages/ModulesPage.tsx` + `web/src/api.ts`
- **Migration**: 016_credentials.sql（新表 credentials + module_sources）+ 017_state_backend_credential.sql（改表 state_backends / workspaces / modules）
- **Compatibility**: 旧 localStorage 凭据不自动迁移；旧默认 state_backends 行（id=0）保留且 credential_id=NULL（仍走 oidc）；旧 RegisterModule 调用（无 credential_id 字段）继续工作（公开仓库语义）
