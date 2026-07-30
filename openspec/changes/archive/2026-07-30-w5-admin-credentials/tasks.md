# Tasks: w5-admin-credentials

## 01-凭据中心后端（W5-A）

### 1.1 数据库 migration

- [x] 1.1.1 写 `server/cmd/migrate/migrations/016_credentials.sql`：新表 `credentials`（kind/name/credential_type/target_host/secret_blob/secret_ref/username/status/last_used_at/created_at/updated_at + UNIQUE(kind,name)）+ 新表 `module_sources`（name/git_url/default_branch/credential_id/is_default/created_at/updated_at + UNIQUE(git_url)）+ seed 一条默认 module_sources。
- [x] 1.1.2 写 `server/cmd/migrate/migrations/017_state_backend_credential.sql`：ALTER state_backends ADD credential_id；ALTER workspaces ADD credential_id；ALTER modules ADD git_credential_id。
- [x] 1.1.3 同步复制到 `server/pkg/db/migrations/`（修复 TD-003 embedded migration lag）。
- [x] 1.1.4 写测试：在 dev PG 跑 migration 016/017，验证 schema + UNIQUE 约束 + FK 生效。

### 1.2 SecretStore（AES-GCM）

- [x] 1.2.1 新建 `server/core/secrets/aes.go`：`SecretStore{ key []byte }` + `NewSecretStore()`（密钥来自 `AETHER_SECRET_KEY` base64，缺失随机生成 + WARN）+ `Encrypt(plain, aad) (string, error)` + `Decrypt(blob, aad) (string, error)`。
- [x] 1.2.2 测试任务：`server/core/secrets/aes_test.go` —— round-trip / tamper detect（改密文最后一字节）/ AAD mismatch reject / 缺失密钥 fallback 警告。

### 1.3 CredentialsRepo

- [x] 1.3.1 新建 `server/data/repo/credentials.go`：`CredentialsRepo{ pool, store *SecretStore }` + `Create/List/Get/Resolve/TouchLastUsed/Delete`（手写 SQL，因密文列特殊）。
- [x] 1.3.2 `Resolve(ctx, id)` 内部专用：解密返回明文 (username, secret)；外部 API 永不调用。
- [x] 1.3.3 测试任务：CRUD round-trip + secret_blob 不出现在 List/Get 返回值。

### 1.4 ModuleSourceRepo

- [x] 1.4.1 新建 `server/data/repo/module_sources.go`：`Upsert/List/Delete/SetDefault`。
- [x] 1.4.2 测试任务：Upsert + UNIQUE(git_url) 冲突 + is_default 唯一性维护。

## 02-Admin Connect API（W5-B）

### 2.1 proto 定义

- [x] 2.1.1 新建 `contracts/platform/v1/admin/dto.proto`：Credential / TestResult / SaveStateBackendRequest / StateBackend / SaveModuleSourceRequest / ModuleSource / SaveWorkspaceRequest / Workspace / CreateTeamRequest / Team 等消息。
- [x] 2.1.2 新建 `contracts/platform/v1/admin/srv.proto`：`service AdminService` 12 RPC。
- [x] 2.1.3 运行 `buf lint` + `buf generate`（Go + TS）。

### 2.2 Handler 实现

- [x] 2.2.1 新建 `server/api/connect/admin.go`：`AdminHandler` 注入 `pool, store, audit`，实现 12 RPC。
- [x] 2.2.2 Credentials RPC：Create（Encrypt+Create）/ List（不返回 secret）/ Delete / Test（解密 → git ls-remote 或 S3 HeadBucket，10s 超时）。
- [x] 2.2.3 State Backend RPC：Save（校验 access_style↔credential_id 组合）/ List / Delete。
- [x] 2.2.4 ModuleSource / Workspace / Team RPC。
- [x] 2.2.5 在 `server/internal/server/connect.go` 注册 AdminHandler 到拦截器链。
- [x] 2.2.6 删除 `server/api/http/admin.go` + `server/internal/server/server.go` 的 `/admin/` gin 挂载。
- [x] 2.2.7 测试任务：每个 RPC 的 happy path + RBAC allow/deny（bootstrap admin allow，无 binding deny）+ audit_logs 落地。

### 2.3 RBAC action 注册

- [x] 2.3.1 在 bootstrap admin 的 role_bindings seed 里加 wildcard action（或显式列出 admin.* action）。
- [x] 2.3.2 测试任务：EvaluateRBAC 对每个 admin.* action 在 platform/admin binding 下 allow。

## 03-GoGitProvider CloneAuth 注入（W5-C）

### 3.1 接口升级

- [x] 3.1.1 改 `server/core/adapters/git/git.go`：加 `CloneAuth{ Username, Password, SSHKey }` + `Clone` 签名加 `auth *CloneAuth` 参数。
- [x] 3.1.2 改 `server/core/adapters/git/gogit.go`：`applyCredentials` 改为接收 `auth *CloneAuth`（不再读 env），nil=公开仓库。
- [x] 3.1.3 新建 `server/core/secrets/resolver.go`：`CredentialResolver` 接口 + 实现（用 CredentialsRepo.Resolve + zero-after-use）。

### 3.2 调用点改造

- [x] 3.2.1 `server/core/registry/service.go`：`RegisterModuleInput` 加 `GitCredentialID *int64`；Clone 前 Resolve → CloneAuth 传入。
- [x] 3.2.2 `server/api/connect/registry.go`：删除 `os.Setenv("GIT_TOKEN")` + defer restore（line 89-105）；改读 `modules.git_credential_id` 或 `module_sources.credential_id`。
- [x] 3.2.3 `server/core/workspace/manager.go`：Clone infra-repo 时从 `workspaces.credential_id` Resolve → CloneAuth 传入。
- [x] 3.2.4 测试任务：mock GitProvider 验证 CloneAuth 字段正确传递；并发注册两个不同凭据模块，验证无 env 串扰（race 测试）。

## 04-前端重写（W5-D）

### 4.1 api.ts

- [x] 4.1.1 删除 `saveStateBackend` / `saveWorkspace`（raw fetch 版）/ `resolveGitTokenForURL` / `pendingGitToken` / `authInterceptor` 的 x-git-token 分支。
- [x] 4.1.2 新增 `adminClient`（Connect-ES）+ 12 个调用函数。
- [x] 4.1.3 运行 `pnpm build`（或 npm）验证 TS 编译。

### 4.2 AdminPage.tsx

- [x] 4.2.1 重写为两个 Tab：凭据（Segmented Git|State + 表格 + 添加 Modal）+ 后端（State 后端 / 执行仓库 / 模块源仓库 / 团队）。
- [x] 4.2.2 凭据 Tab：表格 + 添加 Modal + TestCredential 真实调用 + 删除 Popconfirm。
- [x] 4.2.3 后端 Tab State：表格 + 添加/编辑 Drawer，凭据 Select + access_style↔credential_id 联动禁用。
- [x] 4.2.4 后端 Tab infra-repo：单卡片，凭据 Select。
- [x] 4.2.5 后端 Tab 模块源：表格 + 添加/编辑，凭据 Select + is_default。
- [x] 4.2.6 后端 Tab 团队：CreateTeam + ListTeams 真接口。
- [x] 4.2.7 删除 Provider 配置 / 执行配置 Tab。

### 4.3 ModulesPage.tsx

- [x] 4.3.1 Git 源改 `AutoComplete`（options from ListModuleSources），选中自动带 credential_id。
- [x] 4.3.2 访问凭据改 `Select`（options from ListCredentials kind=git）。
- [x] 4.3.3 团队下拉从 `ListTeams` 拉取（替换 hardcoded）。
- [x] 4.3.4 PublishCatalogItem 团队下拉同步改造。

### 4.4 前端验证

- [x] 4.4.1 手测：Admin 加 git 凭据 → 测试连接 → ok；State 后端选凭据保存 → 表格看到；infra-repo 选凭据保存；模块注册 Git 源下拉 → 凭据自动带出 → 提交成功（无 localStorage 残留）。
- [x] 4.4.2 清空浏览器 localStorage 后重测，确认流程不依赖 localStorage。

## 05-文档与归档（W5-E）

### 5.1 同步 docs

- [x] 5.1.1 更新 `docs/06-云账号与凭据管理.md` §4a：从"W2 提案"改"MVP 已落地（AES-GCM fallback）"。
- [x] 5.1.2 更新 `docs/09-代码生成机制.md` §6.1：注入路径 env var → CloneAuth。
- [x] 5.1.3 更新 `docs/04-数据库设计.md` §2：新增 credentials / module_sources 表 + state_backends/workspaces/modules 新列。
- [x] 5.1.4 更新 `docs/21-运维Runbook.md` §1a：TD-004（Provider/Executor UI 移除）+ TD-005（AES-GCM fallback 待 Vault）。

### 5.2 specs

- [x] 5.2.1 写 `specs/21-管理凭据中心.md`（ADDED）。
- [x] 5.2.2 写 `specs/22-管理后端配置.md`（ADDED）。
- [x] 5.2.3 改 `specs/16-云账号与凭据管理.md`（MODIFIED）§4a 提升为 MVP。

### 5.3 归档

- [x] 5.3.1 `/opsx:review w5-admin-credentials`。
- [x] 5.3.2 `/opsx:archive w5-admin-credentials`。

### 5.4 桌面审计报告

- [x] 5.4.1 更新桌面审计报告，覆盖本轮 Admin 重构（统一凭据中心 + RBAC 接入 + Apple HIG IA 重设计）。

## 06-最终验证

- [x] 6.1 `go build ./... && go vet ./... && go test ./...`
- [x] 6.2 `cd web && pnpm build`
- [x] 6.3 `scripts/walking-skeleton/run.sh` 端到端跑通。
- [x] 6.4 安全 review：grep 确认无 secret 明文进响应/日志。
