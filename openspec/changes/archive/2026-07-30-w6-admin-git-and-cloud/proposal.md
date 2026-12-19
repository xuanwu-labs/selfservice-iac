# w6-admin-git-and-cloud

## Why

W5 把凭据中心落地了，但**产品体验仍有残余痛点**（用户反馈"还是不够好用"）：

| W5 残余痛点 | 后果 |
|---|---|
| Admin 两 Tab：凭据 / 后端 | 用户录私有模块仓库要**跨 Tab 跳转**：先去"凭据"录 token，再去"后端 → 模块源仓库"建源关联它 |
| 模块注册页有"Git 凭据"下拉 | 选了模块源已自带凭据，再选一次凭据是**冗余**（违反 Delegation） |
| alicloud AK/SK 散在 credentials 表 kind=cloud | **偏离 D23**：云账号应是独立治理对象（cloud_accounts 表），Bootstrap AK 是它的属性 |
| 没有"云账号"概念 | 用户无法表达"这把 AK 管哪个 alicloud 账号"；没有团队授权矩阵 |

**根因**：W5 把"凭据"作为顶层实体暴露给用户，但用户心智里只有两个东西——「我有个 Git 仓库（URL+token）」和「我有个云账号（provider+AK/SK）」。凭据应该是这两个实体的**隐式属性**，不该让用户单独管理。

## What Changes

**影响层级**：平台层（Admin IA + 凭据隐式化 + 云账号落地 D23 + 团队授权矩阵）。**兼容性**：W5 的 credential_id 参数保留（标 DEPRECATED），新 token-inline 路径优先；旧数据（alicloud-prod 凭据）由 migration 019 自动迁移为 cloud_account。

### 新增（ADDED）

- **Admin 三 Tab IA**（Git 仓库 / 云账号 / 后端）：每个 Tab 一个心智模型，凭据**隐式**——用户录 Git 仓库 URL+token 或云账号 AK/SK 时，后端自动建凭据行并关联，用户永远不直接操作"凭据"。
- **Git 仓库一步录入**：`SaveModuleSource` + `SaveWorkspace` 加 `token` + `token_username` 字段（inline 凭据），后端 `upsertInlineCredential` 自动 Encrypt 存 credentials(kind=git) + 关联。模块注册页**删除 Git 凭据字段**（选源即选凭据，Delegation）。
- **云账号落地 D23**：`SaveCloudAccount` / `ListCloudAccounts` / `DeleteCloudAccount` 3 RPC，Bootstrap AK/SK inline 录入（自动建 credentials(kind=cloud, credential_type=bootstrap) + 关联 cloud_accounts.bootstrap_credential_id）。
- **团队授权矩阵**：`team_cloud_grants` 表（migration 019）+ `SaveTeamGrant` / `ListTeamGrants` / `DeleteTeamGrant` 3 RPC。MVP allowed_layers/env_scope 空数组 = 全允许（不强制）；`ListCloudAccounts(team_id)` 按 grant 过滤。
- **migration 019**：team_cloud_grants 表 + cloud_accounts.bootstrap_credential_id 列 + alicloud-prod 凭据自动迁移为 cloud_account 行。
- **CredentialsRepo.FindByName / UpdateSecret**：支撑 inline 凭据的"找到则更新，否则创建"模式。

### 修改（MODIFIED）

- `SaveModuleSourceRequest` / `SaveWorkspaceRequest`：保留 credential_id（DEPRECATED），新增 token + token_username（W6 优先）。
- spec/cloud-credentials：补充 Git 仓库/云账号 inline 凭据路径。

### 移除（REMOVED）

- 前端 AdminPage "凭据"独立 Tab 的 Git 部分（kind=git 凭据改为隐式）。State 凭据（kind=state，aksk）保留显式（无父实体可 inline）。

## Capabilities

### New Capabilities

- `admin-git-sources`（→ `specs/admin-git-sources/spec.md` ADDED）：Git 仓库 = URL + 凭据一步录入，模块注册页下拉选择即继承凭据。
- `cloud-account-grants`（→ `specs/cloud-account-grants/spec.md` ADDED）：云账号（D23 第一层 Bootstrap）+ 团队授权矩阵（D23 第三层过滤）。

### Modified Capabilities

- `cloud-credentials`：Git/云账号 inline 凭据路径补充。

## Impact

- **Affected Layers**: 平台层（Admin / 凭据隐式化 / D23 云账号 / 授权矩阵）
- **Affected Docs**: docs/06 §2（三层模型 Bootstrap 落地）+ §3（授权矩阵落地）；docs/04 §2.12（team_cloud_grants）
- **Affected Specs**: spec/admin-git-sources ADDED + spec/cloud-account-grants ADDED + spec/cloud-credentials MODIFIED
- **Affected Code**: 新 migration 019；proto 加 6 RPC + 2 字段；admin.go 加 6 RPC + upsertInlineCredential helper + SaveModuleSource/SaveWorkspace 改造；credentials.go 加 FindByName/UpdateSecret/ErrCredentialNotActive；前端 AdminPage 重写三 Tab + ModulesPage 删凭据字段 + RequestFormModal 加云账号 Select + 团队下拉接 ListTeams
- **Migration**: 019_team_cloud_grants.sql（team_cloud_grants 表 + cloud_accounts.bootstrap_credential_id + alicloud-prod 数据迁移）
- **Compatibility**: W5 credential_id 字段保留（DEPRECATED）；alicloud-prod 凭据自动迁移；旧 AdminPage "凭据"Tab 的 Git 部分移除（功能合并到 Git 仓库 Tab）
