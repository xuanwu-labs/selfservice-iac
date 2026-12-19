# Design: w6-admin-git-and-cloud

## 01-产品哲学（Apple HIG 在 W5 基础上的二次优化）

W5 落地了统一凭据中心，但**把"凭据"暴露为顶层实体**本身是个产品错误。用户的心智模型只有两个东西：

- 「我有个 **Git 仓库**」（URL + 怎么访问它）
- 「我有个 **云账号**」（哪个云 + AK/SK）

凭据是这两个实体的**属性**，不该让用户单独管理。W6 把凭据**隐式化**：用户在 Git 仓库表单录 token，或在云账号表单录 AK/SK 时，后端自动建凭据行并关联。用户永远不直接看到"凭据"这个词（除了 State 后端的 aksk —— 它没有父实体可 inline）。

### Apple HIG 三原则（W6 强化）

1. **Clarity**：三 Tab = 三个心智模型（Git 仓库 / 云账号 / 后端），不再按"凭据/后端"这种实现细节分。
2. **Delegation**：模块注册页**无凭据字段**——选 Git 仓库 = 选凭据（从源继承）。
3. **Feedback**：每个表单一个保存按钮即落库；云账号/模块源保存后凭据自动加密入库。

## 02-数据模型（migration 019）

### 2.1 新表 `team_cloud_grants`（D23 授权矩阵）

```sql
CREATE TABLE team_cloud_grants (
    id                BIGINT PRIMARY KEY,
    team_id           BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    cloud_account_id  BIGINT NOT NULL REFERENCES cloud_accounts(id) ON DELETE CASCADE,
    allowed_layers    JSONB NOT NULL DEFAULT '[]',   -- [] = all (MVP permissive)
    env_scope_json    JSONB NOT NULL DEFAULT '[]',   -- [] = all
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    granted_by        TEXT NOT NULL DEFAULT '',
    UNIQUE(team_id, cloud_account_id)
);
```

MVP 简化：不实现 `iam_role_template` / `budget_quota_cents` / `expires_at`（Phase 2）。空数组 = 全允许（避免 MVP 过度限制阻塞测试）。

### 2.2 cloud_accounts 加 bootstrap_credential_id

```sql
ALTER TABLE cloud_accounts ADD COLUMN bootstrap_credential_id BIGINT NULL REFERENCES credentials(id) ON DELETE SET NULL;
```

Bootstrap AK 成为 cloud_account 的属性（不再是孤立凭据行），符合 D23 第一层模型。

### 2.3 数据迁移（alicloud-prod 升级）

migration 019 用 `INSERT...SELECT` 把 W5 时代的 `credentials(name='alicloud-prod')` 升级为 cloud_accounts 行（id=9000000001, provider='aliyun'），bootstrap_credential_id 指向原凭据行。幂等（ON CONFLICT DO NOTHING）。

## 03-凭据隐式化（核心机制）

### 3.1 upsertInlineCredential helper

`AdminHandler.upsertInlineCredential(ctx, kind, name, credentialType, host, username, secret)`：
1. `CredentialsRepo.FindByName(kind, name)` 找现有行
2. 找到 → `UpdateSecret`（重新 Encrypt 覆盖）
3. 没找到 → `Create`（新建）

命名约定：
- Git 仓库 → `src:<module_source_name>`
- Infra-repo → `workspace:<name>`
- 云账号 → `cloud:<provider>:<account_id>`

### 3.2 SaveModuleSource / SaveWorkspace 改造

新增 `token` + `token_username` 字段。逻辑：
- `token != ""` → upsertInlineCredential 拿到 cred_id → Upsert module_source 带 credential_id
- `credential_id != ""`（W5 兼容）→ 直接用
- 都空 → 公开仓库（credential_id = nil）

### 3.3 SaveCloudAccount 改造

新增 `bootstrap_access_key` + `bootstrap_secret_key`。逻辑：
- 两者都非空 → upsertInlineCredential(kind=cloud, credential_type=bootstrap) → cloud_account.bootstrap_credential_id
- 更新时空 → COALESCE 保留原值

## 04-API（6 新 RPC + 2 字段）

### 4.1 CloudAccount RPC

- `SaveCloudAccount(SaveCloudAccountRequest) → SaveCloudAccountResponse`：upsert cloud_accounts + inline bootstrap 凭据
- `ListCloudAccounts(ListCloudAccountsRequest{team_id?}) → ListCloudAccountsResponse`：可选按 team 的 grant 过滤
- `DeleteCloudAccount(DeleteCloudAccountRequest) → DeleteCloudAccountResponse`

`CloudAccount` 响应**不含 AK/SK**，只有 `has_bootstrap_credential: bool`。

### 4.2 TeamGrant RPC

- `SaveTeamGrant` / `ListTeamGrants` / `DeleteTeamGrant`
- 响应带 denormalized `team_name` + `cloud_account_name`

## 05-前端三 Tab

### Tab 1: Git 仓库
- 表格（名称/URL/访问[私有已配token|公开]/默认/操作）
- Drawer 单表单：名称/URL/分支/访问方式(Radio 公开|私有)/私有时展开 用户名+Token
- 模块注册页 AutoComplete 选项带"私有/公开"标识，选中即继承凭据（无凭据字段）

### Tab 2: 云账号
- 上半：云账号表格 + Drawer（provider/account_id/region/Bootstrap AK/SK）
- 下半：团队授权矩阵表格 + Drawer（团队/云账号/允许层/允许环境/启用）

### Tab 3: 后端
- State 后端（aksk 时凭据 Select 来自 kind=state）
- 执行仓库 infra-repo（token inline）
- State 凭据（kind=state，aksk，显式 —— 无父实体）
- 团队

## 06-验收

- migration 019 applied；alicloud-prod 升级为 cloud_account
- `SaveCloudAccount(inline AK/SK)` → cloud_account + 自动建 bootstrap 凭据（curl 验证通过）
- `SaveModuleSource(inline token)` → module_source + 自动建 git 凭据（curl 验证通过）
- `SaveTeamGrant` + `ListCloudAccounts(team_id)` 过滤生效（curl 验证通过）
- 模块注册页**无凭据字段**；选源后显示"已自动使用仓库凭证"
- 申请工单页有云账号 Select + 团队下拉接 ListTeams
- 前端 tsc + vite build 全过

## 07-不做（本轮外）

OIDC 联邦执行凭据（Phase 2）；iam_role_template / budget_quota（Phase 2）；后端强制拒绝未授权申请（MVP 只 UI 过滤）；请求 proto 加 cloud_account_id（Executor 落地后）；Executor 本身（W2-07/08，下一轮）
