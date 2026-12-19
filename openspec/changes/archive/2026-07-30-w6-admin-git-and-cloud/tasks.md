# Tasks: w6-admin-git-and-cloud

## 01-数据库

- [x] 1.1 migration 019：team_cloud_grants 表 + cloud_accounts.bootstrap_credential_id + alicloud-prod 数据迁移
- [x] 1.2 同步到 pkg/db/migrations
- [x] 1.3 dev DB 验证 migration applied + 数据迁移生效

## 02-proto

- [x] 2.1 dto.proto：CloudAccount / SaveCloudAccountRequest / TeamCloudGrant / SaveTeamGrantRequest 等
- [x] 2.2 srv.proto：6 新 RPC（SaveCloudAccount/ListCloudAccounts/DeleteCloudAccount + SaveTeamGrant/ListTeamGrants/DeleteTeamGrant）
- [x] 2.3 改 SaveModuleSourceRequest / SaveWorkspaceRequest 加 token + token_username
- [x] 2.4 buf lint + generate（Go + TS）

## 03-后端

- [x] 3.1 credentials.go：FindByName / UpdateSecret / ErrCredentialNotActive
- [x] 3.2 admin.go：upsertInlineCredential helper
- [x] 3.3 SaveModuleSource / SaveWorkspace 改造（token-inline）
- [x] 3.4 SaveCloudAccount / ListCloudAccounts / DeleteCloudAccount
- [x] 3.5 SaveTeamGrant / ListTeamGrants / DeleteTeamGrant
- [x] 3.6 helper：cloudAccountRow / teamGrantRow / cloudAccountToProto / teamGrantToProto / layersToJSON / lookupTeamName / lookupCloudAccountName / orDefault / mustParseID / joinStrings
- [x] 3.7 测试任务：go build + go vet + go test -short + curl e2e（SaveCloudAccount/SaveModuleSource/SaveTeamGrant 全绿）

## 04-前端

- [x] 4.1 api.ts：saveModuleSource/saveWorkspace 改 token-inline + saveCloudAccount/listCloudAccounts/deleteCloudAccount + saveTeamGrant/listTeamGrants/deleteTeamGrant + mapCloudAccount/mapTeamGrant
- [x] 4.2 AdminPage 三 Tab 重写：Git 仓库（合并录入）/ 云账号（D23）/ 后端（State+infra+State 凭据+团队）
- [x] 4.3 ModulesPage：删 Git 凭据字段 + AutoComplete 带私有/公开标识 + onSelectGitSource 继承 credentialId + 手动 URL 引导
- [x] 4.4 RequestFormModal：加目标云账号 Select + 团队下拉接 ListTeams
- [x] 4.5 测试任务：tsc --noEmit + vite build 全过

## 05-文档 + 归档

- [x] 5.1 OpenSpec change：proposal/design/tasks/specs（admin-git-sources ADDED + cloud-account-grants ADDED）
- [x] 5.2 docs/06 §2 + §3 同步（Bootstrap 落地 + 授权矩阵落地）
- [x] 5.3 openspec validate + archive

## 06-最终验证

- [x] 6.1 go build + vet + test -short
- [x] 6.2 tsc + vite build
- [x] 6.3 curl e2e（CloudAccount inline / ModuleSource inline / TeamGrant 过滤）
- [x] 6.4 commit
