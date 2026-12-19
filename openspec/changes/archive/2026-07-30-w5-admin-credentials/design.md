# Design: w5-admin-credentials

## 01-设计哲学（Apple HIG 三原则落地）

诊断当前 Admin 是"杂物间"：每个 tab 独立造一套凭据幻觉（见 proposal.md）。本设计按 Apple HIG 三原则端到端重写：

### Clarity（清晰）

Admin 只暴露**两个核心心智模型**，不再按实现细节分类：

- **凭据 (Credentials)**：一切"我如何访问外部系统"的密钥，统一一处录入。
- **后端 (Backends)**：一切"平台使用的基础设施配置"，挂接凭据。

旧"State 后端 / Git 凭证 / 执行仓库"三个 Tab → 合并为"凭据 + 后端"两个 Tab。用户想的是"我要给平台一把访问 MinIO 的钥匙"和"我要让平台用一个 MinIO 当 State 后端"，而不是"State 后端在哪、Git 凭证在哪"。

### Delegation（委派）

所有需要凭据的地方（模块注册 / State 后端 / infra-repo / 模块源仓库）**只做下拉选择**，密钥永远只在凭据中心一处录入。这是消除"杂物间"的核心：杜绝重复录入 → 杜绝不同步 → 杜绝"两套假实现"。

### Feedback（反馈）

每个操作**即时验证**：添加凭据 → 测试连接 → 入库；保存 State 后端 → 立刻在表格看到新行；模块注册 → 提交即成功，无 localStorage 残留。删除当前 `handleTestConnection` 的 `setTimeout` 伪造，所有"按钮"都接真实接口。

---

## 02-信息架构（IA）

```
管理设置 (Admin)
├── 凭据 (Credentials)            ← 新中心，所有密钥唯一录入点
│   ├── Git 仓库凭据              (kind=git, credential_type: https_token | ssh_key)
│   └── State 后端凭据            (kind=state, credential_type: aksk)
└── 后端 (Backends)              ← 平台使用的基础设施配置
    ├── State 后端               (引用 state 凭据；access_style=aksk 必填)
    ├── 执行仓库 (Infra Repo)    (引用 git 凭据)
    └── 模块源仓库 (Module Repo)  (引用 git 凭据，可设 is_default)
```

**淘汰**：Provider 配置 / 执行配置（纯前端展示态，本轮移除，doc 21 §1a 登记 TD-004 待 Phase 2 通过真正的 spec/executor 配置接口接入）。

模块注册页联动：
- **Git 源** → `AutoComplete`（来自 `ListModuleSources`，选中自动带 credential_id）；保留手动输入兜底（手动输入时必须再选一条 git 凭据）。
- **访问凭据** → `Select`（来自 `ListCredentials(kind=git)`）。
- **团队下拉** → `Select`（来自 `ListTeams`，替换 hardcoded 三项）。

---

## 03-数据模型

### 3.1 新表 `credentials`（migration 016）

```sql
CREATE TABLE IF NOT EXISTS credentials (
    id              BIGINT       PRIMARY KEY,                    -- snowflake
    kind            TEXT         NOT NULL                        -- 'git' | 'state' (Phase 2: 'cloud'|'registry')
                    CHECK (kind IN ('git','state','cloud','registry')),
    name            TEXT         NOT NULL,                       -- "Gitea 平台 Token" / "MinIO AK/SK"
    credential_type TEXT         NOT NULL,                       -- git: 'https_token'|'ssh_key'; state: 'aksk'
    target_host     TEXT         NOT NULL DEFAULT '',            -- git: host；state: endpoint host。用于按 URL 自动匹配
    secret_blob     TEXT         NOT NULL DEFAULT '',            -- AES-256-GCM 密文 base64（见 §4）
    secret_ref      TEXT         NOT NULL DEFAULT '',            -- Phase 2: vault://path
    username        TEXT         NOT NULL DEFAULT '',            -- git: oauth2 / 用户名；state: Access Key
    status          TEXT         NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active','revoked','expired')),
    last_used_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    UNIQUE (kind, name)
);
-- MVP scope_type 固定 'platform'（不存字段）；多团队隔离 Phase 2 加 scope_type/scope_id 列
```

**约束**：
- 唯一性 `UNIQUE(kind, name)`：同 kind 下名称唯一。
- `secret_blob` **永不通过任何 API 返回**。
- `credential_type` 与 `kind` 的合法组合由应用层校验（git: https_token/ssh_key；state: aksk）。

### 3.2 新表 `module_sources`（migration 016）

```sql
CREATE TABLE IF NOT EXISTS module_sources (
    id              BIGINT       PRIMARY KEY,                    -- snowflake
    name            TEXT         NOT NULL,                       -- "原子层主仓库"
    git_url         TEXT         NOT NULL,                       -- git@... or https://...
    default_branch  TEXT         NOT NULL DEFAULT 'main',
    credential_id   BIGINT       NULL REFERENCES credentials(id),-- NULL=公开仓库
    is_default      BOOLEAN      NOT NULL DEFAULT FALSE,         -- 模块注册页默认选中
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT now(),
    UNIQUE (git_url)
);
-- seed: 一条默认行（指向当前默认 git source，credential_id=NULL）
```

### 3.3 改表（migration 017）

```sql
-- state_backends: 加 credential_id（aksk 必填，oidc/anonymous 禁用，应用层校验）
ALTER TABLE state_backends ADD COLUMN credential_id BIGINT NULL REFERENCES credentials(id);
UPDATE state_backends SET credential_id = NULL WHERE id = 0;

-- workspaces: 加 credential_id（infra-repo 克隆凭据）
ALTER TABLE workspaces ADD COLUMN credential_id BIGINT NULL REFERENCES credentials(id);
UPDATE workspaces SET credential_id = NULL WHERE id = 1;

-- modules: 加 git_credential_id（落地 doc 06 §4a + doc 09 §6.1，NULL=公开仓库）
ALTER TABLE modules ADD COLUMN git_credential_id BIGINT NULL REFERENCES credentials(id);
```

### 3.4 设计权衡

| 决策点 | 选择 | 理由 |
|---|---|---|
| 统一表 vs 多表 | **统一 `credentials`** | doc 06 §4a 已论证：单一 SecretStore / 统一轮换 / 统一审计 / 统一注入路径 |
| scope_type 字段 | **MVP 不加**（隐式 platform） | 多团队隔离是 Phase 2，提前加列徒增复杂度 |
| 密文存储 | **AES-GCM 密文落 DB** | D23 要求"DB 不存明文"；MVP 无 Vault，AES-GCM 是 docs/06 §2 + docs/06a Day-0 写明的 "平台内嵌 secret store" fallback |
| credential_type | **应用层校验组合** | PG CHECK 难表达 kind↔type 依赖，应用层更清晰 |
| secret_ref 列 | **预留** | Phase 2 迁 Vault 时只改注入路径，schema 不动 |

---

## 04-SecretStore（AES-256-GCM）

新建 `server/core/secrets/aes.go`：

```go
type SecretStore struct{ key []byte }

// 密钥来源：AETHER_SECRET_KEY（base64 编码 32 字节）；缺失启动随机生成 + WARN（dev only）
func NewSecretStore() (*SecretStore, error)

// Encrypt: AES-256-GCM(plaintext, key, nonce=random_12B, aad=kind|name) → base64
// nonce 每次随机（防重放），与密文一起存（base64 前缀 12B）
func (s *SecretStore) Encrypt(plain, aad string) (string, error)

// Decrypt: 校验 aad（防"剪贴板挪用"），失败返回 error
func (s *SecretStore) Decrypt(blob, aad string) (string, error)
```

**安全契约**：
- 标准库 `crypto/aes` + `crypto/cipher`，无外部依赖。
- aad = `kind + "|" + name`：防止把 git 凭据密文拷贝到 state 凭据行重放。
- 内存明文用后立即 zero（defer 中 `for i := range b { b[i] = 0 }`）。
- **日志永不记录明文**；error message 不含 secret 片段。
- 密钥缺失时随机生成 → 每次重启密钥变 → 旧密文解不开 → 启动 WARN + 文档要求生产设置 `AETHER_SECRET_KEY`。

**Repo 层 `data/repo/credentials.go`**（手写 SQL，因密文列特殊处理）：
- `Create(ctx, kind, name, ctype, host, username, secret) → id`：写入前 Encrypt。
- `List(ctx, kind?) → []Credential`：返回元数据，**不含 secret**。
- `Get(ctx, id) → Credential`：返回元数据。
- `Resolve(ctx, id) → (username, secret, error)`：**内部专用**，解密返回明文；仅供 GitProvider/StateBackend 注入路径调用，handler 永不返回。
- `TouchLastUsed(ctx, id)`：注入成功后更新 last_used_at。
- `Delete(ctx, id)`。

---

## 05-后端 API（Admin REST → Connect-RPC）

### 5.1 迁移决策

Admin 接口从 gin REST 迁到 **Connect-RPC**，复用现有 `ConnectAuth / ConnectRBAC / ConnectAudit / ConnectRateLimit` 拦截器链（admin REST 之前完全绕过这些）。这同时解决了"admin 操作安全裸奔"问题。

### 5.2 新 proto `contracts/platform/v1/admin/`

```proto
service AdminService {
  // ---- Credentials ----
  rpc CreateCredential(CreateCredentialRequest) returns (Credential);
  rpc ListCredentials(ListCredentialsRequest) returns (ListCredentialsResponse);
  rpc DeleteCredential(DeleteCredentialRequest) returns (google.protobuf.Empty);
  rpc TestCredential(TestCredentialRequest) returns (TestResult);

  // ---- State Backends ----
  rpc SaveStateBackend(SaveStateBackendRequest) returns (StateBackend);
  rpc ListStateBackends(google.protobuf.Empty) returns (ListStateBackendsResponse);
  rpc DeleteStateBackend(DeleteStateBackendRequest) returns (google.protobuf.Empty);

  // ---- Module Sources ----
  rpc SaveModuleSource(SaveModuleSourceRequest) returns (ModuleSource);
  rpc ListModuleSources(google.protobuf.Empty) returns (ListModuleSourcesResponse);

  // ---- Workspaces (infra-repo) ----
  rpc SaveWorkspace(SaveWorkspaceRequest) returns (Workspace);

  // ---- Teams ----
  rpc CreateTeam(CreateTeamRequest) returns (Team);
  rpc ListTeams(google.protobuf.Empty) returns (ListTeamsResponse);
}
```

### 5.3 消息字段契约

**`CreateCredentialRequest`**（明文 secret 仅 Create 时进，TLS 传输）：
```proto
message CreateCredentialRequest {
  string kind = 1;              // 'git' | 'state'
  string name = 2;
  string credential_type = 3;   // git: https_token|ssh_key; state: aksk
  string target_host = 4;
  string username = 5;
  string secret = 6;            // 明文，仅本字段传输；之后不可读
}
```

**`Credential`**（响应，**不含 secret**）：
```proto
message Credential {
  string id = 1;
  string kind = 2;
  string name = 3;
  string credential_type = 4;
  string target_host = 5;
  string username = 6;
  bool has_secret = 7;          // 替代 secret 字段
  string status = 8;
  string last_used_at = 9;      // ISO8601，空串=未用过
  string created_at = 10;
}
```

**`TestCredentialRequest{credential_id}` → `TestResult{ok, message, latency_ms}`**：
- 服务端 `Resolve(credential_id)` → 解密明文 → 真实调用 → 返回结果。
- git: `git ls-remote <url>`（用 `os/exec`，超时 10s）。
- state: S3 `HeadBucket`（用 AWS SDK，超时 10s）。
- 失败 message 不含 secret（如 "401 Unauthorized" 而非 token 片段）。

**`SaveStateBackendRequest`**：
```proto
message SaveStateBackendRequest {
  string name = 1;
  string kind = 2;              // s3|oss|local
  string bucket = 3;
  string region = 4;
  string endpoint = 5;
  string access_style = 6;      // oidc|aksk|anonymous
  string credential_id = 7;     // aksk 必填；oidc/anonymous 禁用（应用层校验）
  bool is_default = 8;
  bool encrypt = 9;
  string lock_table = 10;
}
```

**`SaveModuleSourceRequest{name, git_url, default_branch, credential_id, is_default}`**
**`SaveWorkspaceRequest{remote_url, default_branch, credential_id}`**
**`CreateTeamRequest{name, display_name}`** + `Team{id, name, display_name}`

### 5.4 Handler 落位

- `server/api/connect/admin.go`：`AdminHandler` 实现 12 RPC，注入 `*secrets.SecretStore` + `*pgxpool.Pool` + `*audit.AuditLogger`。
- 注册到 `connect.go` 拦截器链（与 catalog/registry/lifecycle 同级）。
- **删除** `server/api/http/admin.go` + `server/internal/server/server.go` 里 `/admin/` gin 挂载。

### 5.5 RBAC scope/action 映射

| RPC | action | scope |
|---|---|---|
| CreateCredential / DeleteCredential | `admin.credentials.write` | platform |
| ListCredentials / TestCredential | `admin.credentials.read` | platform |
| SaveStateBackend / DeleteStateBackend | `admin.backends.write` | platform |
| ListStateBackends | `admin.backends.read` | platform |
| SaveModuleSource / ListModuleSources | `admin.sources.write` / `admin.sources.read` | platform |
| SaveWorkspace | `admin.workspace.write` | platform |
| CreateTeam / ListTeams | `admin.teams.write` / `admin.teams.read` | platform |

Bootstrap admin（migration 015 seed `role=admin scope=platform`）全部 short-circuit。Phase 2 拆细。

### 5.6 凭据注入路径（落地 doc 06 §4a Path A）

**GoGitProvider 升级**：

```go
// server/core/adapters/git/git.go
type CloneAuth struct {
    Username string
    Password string  // https_token
    SSHKey   []byte  // 可选
}

type GitProvider interface {
    // Clone 新增 auth 参数；nil = 公开仓库
    Clone(ctx context.Context, url, ref, dest string, auth *CloneAuth) error
}
```

**调用点改造**：
- `RegistryService.RegisterModule` 入参加 `CredentialResolver`：根据 `modules.git_credential_id` 或 `module_sources.credential_id` 解析明文 → `CloneAuth` → 传 Clone。
- `WorkspaceManager.Clone` 同理：从 `workspaces.credential_id` 解析 infra-repo 凭据。
- **彻底移除** `registry.go:95-105` 的 `os.Setenv("GIT_TOKEN")` + defer restore（race-prone bug）。
- 所有调用点：注入 → 使用 → defer zero byte slice。

**CredentialResolver 接口**（新建 `server/core/secrets/resolver.go`）：
```go
type CredentialResolver interface {
    ResolveGit(ctx context.Context, credentialID int64) (*git.CloneAuth, error)
    ResolveState(ctx context.Context, credentialID int64) (accessKey, secretKey string, error)
}
```
实现内部用 `repo.Resolve` + zero-after-use。

---

## 06-前端重写

### 6.1 AdminPage.tsx — 两 Tab

**Tab 1：凭据 (Credentials)**
- 顶部 `Segmented`：`Git` | `State`（默认 Git）。
- 表格列：名称 / 类型 / 目标 / 状态 / 最后使用 / 操作（测试 / 删除）。
- 「添加凭据」按钮 → 弹 Modal（不是 inline form）：
  - 名称（必填）、凭据类型（git: HTTPS Token | SSH Key；state: AK/SK）、目标 host、用户名、密钥（Password 框）。
- 测试按钮 → 真实调用 `TestCredential`，行内 `Tag` 显示 ok / latency。

**Tab 2：后端 (Backends)**
- **State 后端**：表格（名称 / 类型 / Bucket / Endpoint / 凭据 / 默认 / 操作）+「添加 / 编辑」Drawer。表单中凭据为 `Select`（options 来自 `ListCredentials(kind=state)`）。
  - `access_style=aksk` 时凭据必填；`oidc/anonymous` 时禁用凭据选择（Apple 原则：不要问无关问题）。
- **执行仓库 (Infra Repo)**：单卡片表单。Git URL + 默认分支 + Git 凭据 Select（options 来自 `kind=git`）。保存即落 `workspaces`。
- **模块源仓库**：表格 + 添加/编辑。Git URL + 分支 + Git 凭据 Select + `is_default` radio。

### 6.2 ModulesPage.tsx 联动

- **Git 源** → `AutoComplete`（options 来自 `ListModuleSources`，显示 name + url）；选中后自动填 git_url + 关联 credential_id；保留手动输入兜底（手动输入时必须再选一条 git 凭据）。
- **访问凭据** → `Select`（options 来自 `ListCredentials(kind=git)`），替换原自由 Password 框。
- **团队下拉** → `Select`（options 来自 `ListTeams`），替换 hardcoded 三项。
- **彻底删除** `resolveGitTokenForURL` + localStorage `aether_git_credentials` + `pendingGitToken` + `x-git-token` 头分支。

### 6.3 Teams Tab

当前 AdminPage「创建团队」是假实现（只改本地 state）。本轮：
- 保留一个"团队"子区块（放在后端 Tab 底部或独立子 Tab），接 `CreateTeam / ListTeams` RPC。
- 修复 ModulesPage / PublishCatalogItem 的团队下拉从 `ListTeams` 真实拉取。

### 6.4 api.ts 改造

**删除**：
- `saveStateBackend`（raw fetch）、`saveWorkspace`（raw fetch）
- `resolveGitTokenForURL`、`pendingGitToken`、`authInterceptor` 里 `x-git-token` 分支

**新增**：
- `adminClient`（Connect-ES client，挂 `/api` 前缀）
- `createCredential / listCredentials / deleteCredential / testCredential`
- `saveStateBackend / listStateBackends / deleteStateBackend`（Connect 版）
- `saveModuleSource / listModuleSources`
- `saveWorkspace`（Connect 版）
- `createTeam / listTeams`

---

## 07-数据迁移

migration 016/017 落地时：
1. **localStorage `aether_git_credentials` 不自动迁移**（浏览器侧数据，无服务端记录）。文档说明：用户需在 Admin 重新录入一次。
2. `state_backends.id=0` 默认行保留，`credential_id=NULL`（旧 oidc 模式仍工作）。
3. `module_sources` seed 一条默认行，指向当前 ModulesPage 注释里的默认 URL（`github.com/<org>/tf-modules`），`credential_id=NULL`（公开）。
4. `workspaces.id=1` 保留，`credential_id=NULL`（旧 env 注入仍可作为 fallback，但优先用 credential_id）。

---

## 08-安全契约（review checkpoint）

1. **明文不外泄**：任何 GET / List / Test 响应不含 secret。仅 `Credential.has_secret: bool`。
2. **日志不记录明文**：error message / audit entry / structured log 都不含 secret 片段。
3. **AAD 防重放**：AES-GCM 的 aad = `kind|name`，防"密文剪贴板挪用"。
4. **内存清零**：解密后的明文 byte slice 用后 defer zero。
5. **测试连接超时**：git ls-remote / S3 HeadBucket 均设 10s 超时，防恶意 URL 拖垮服务。
6. **RBAC 全覆盖**：所有 Admin RPC 进 Connect 拦截器链（Auth + RBAC + Audit + RateLimit）。
7. **审计可追**：每次 Create/Delete/Save 写 audit_logs（actor=subject from context）。
8. **密钥管理**：生产 MUST 设置 `AETHER_SECRET_KEY`；缺失启动 WARN（dev only）。

---

## 09-验收矩阵

| 维度 | 验收点 |
|---|---|
| 后端编译 | `go build ./... && go vet ./...` 通过 |
| 单测 | SecretStore Encrypt/Decrypt round-trip + tamper detect + AAD mismatch reject |
| 单测 | RBAC 对每个 Admin RPC 的 allow/deny（bootstrap admin allow，无 binding deny） |
| 单测 | GoGitProvider CloneAuth 传递（mock GitProvider 验证 auth 字段） |
| E2E | `scripts/walking-skeleton/run.sh` 跑通：Admin 加凭据 → 加模块源 → 注册模块（无需手敲 token）→ 发布 → 申请 → plan/apply |
| 安全 | grep 确认无 `secret` / `token` 字面量进任何响应结构或日志 |
| 前端 | Admin 凭据添加 git token → 测试连接 → 表格显示 ok |
| 前端 | State 后端选凭据保存 → 表格看到新行 + 凭据名 |
| 前端 | infra-repo 选凭据保存 |
| 前端 | 模块注册 Git 源下拉出现预设 → 凭据自动带出 → 提交成功（浏览器无 localStorage 残留） |
| 文档 | OpenSpec change `/opsx:review` → `/opsx:archive` |
| 文档 | docs/06 §4a / docs/09 §6.1 / docs/21 §1a 同步 |
| 文档 | 桌面审计报告更新 |
