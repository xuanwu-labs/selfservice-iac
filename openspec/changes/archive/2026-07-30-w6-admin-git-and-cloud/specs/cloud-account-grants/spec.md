# Capability: cloud-account-grants（云账号 + 团队授权矩阵，D23）

> ADDED Requirements

落地 D23 第一层（Bootstrap AK）和第三层（团队授权过滤）。云账号是独立治理对象，Bootstrap AK 是它的属性；团队通过授权矩阵访问云账号。

## ADDED Requirements

### Requirement: 云账号是独立治理对象

平台 MUST 把云账号作为独立实体管理（cloud_accounts 表），Bootstrap AK/SK MUST 作为云账号的属性（bootstrap_credential_id FK）关联，MUST NOT 作为孤立凭据行存在。

#### Scenario: 添加云账号 with Bootstrap AK

**WHEN** Admin 通过 `SaveCloudAccount(provider, account_id, bootstrap_access_key, bootstrap_secret_key)` 提交

**THEN** 后端加密 AK/SK 存入 credentials(kind=cloud, credential_type=bootstrap, name="cloud:<provider>:<account_id>")，关联到 cloud_accounts.bootstrap_credential_id；响应 cloud_account 只有 `has_bootstrap_credential: true`，**不含 AK/SK**。

#### Scenario: 编辑云账号保留原 Bootstrap

**WHEN** 编辑现有云账号且 AK/SK 字段留空

**THEN** 后端用 COALESCE 保留原 bootstrap_credential_id（不删除、不覆盖）。

#### Scenario: 列表不返回 AK/SK

**WHEN** 调用 `ListCloudAccounts`

**THEN** 每行只有 `has_bootstrap_credential: bool`，绝不包含 access_key/secret_key 字段。

### Requirement: 团队授权矩阵（D23 第三层）

平台 MUST 维护 `team_cloud_grants` 表声明"哪个团队可在哪个云账号下申请资源"；申请页"目标云账号"下拉 MUST 按当前团队的 grant 过滤。

#### Scenario: 授权团队使用云账号

**WHEN** Admin 通过 `SaveTeamGrant(team_id, cloud_account_id, allowed_layers, env_scope, enabled)` 授权

**THEN** 写入 team_cloud_grants 行；granted_by 记录操作者 subject_id（审计）。

#### Scenario: 按团队过滤可见云账号

**WHEN** 调用 `ListCloudAccounts(team_id=<某团队>)`

**THEN** 只返回该团队有 enabled grant 的 cloud_accounts（JOIN team_cloud_grants）。

#### Scenario: MVP 允许层/环境为空 = 全允许

**WHEN** team_cloud_grants.allowed_layers 或 env_scope_json 为空数组 `[]`

**THEN** MVP 解释为"全部允许"（不过度限制）；Phase 2 改为严格白名单拒绝。

### Requirement: Bootstrap 凭据命名约定

平台 MUST 为 inline 创建的 Bootstrap 凭据使用可预测的命名约定 `cloud:<provider>:<account_id>`，便于审计和去重。

#### Scenario: 云账号 Bootstrap 凭据命名

**WHEN** SaveCloudAccount 创建 inline Bootstrap 凭据

**THEN** 凭据 name 为 `cloud:<provider>:<account_id>`，credential_type 为 `bootstrap`。

### Requirement: 数据迁移（W5 凭据升级）

平台 MUST 自动把 W5 时代孤立存于 credentials 表的 kind=cloud 凭据迁移为 cloud_accounts 行。

#### Scenario: alicloud-prod 自动迁移

**WHEN** migration 019 执行且 credentials 表存在 name='alicloud-prod' 的 kind=cloud 行

**THEN** 创建 cloud_accounts 行（id=9000000001, provider='aliyun'），bootstrap_credential_id 指向原凭据行；原凭据行不变。幂等（ON CONFLICT DO NOTHING）。
