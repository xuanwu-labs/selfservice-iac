# Capability: admin-backends（管理后端配置）

> ADDED Requirements

Admin 后端配置：State 后端 / 执行仓库（infra-repo）/ 模块源仓库的统一管理。所有需要凭据的入口都从凭据中心委派（Apple HIG Delegation），不在本地重复录入。

## ADDED Requirements

### Requirement: State 后端引用凭据

State 后端配置 MUST 通过 `credential_id` 引用凭据中心（kind=state）的凭据，禁止在 state_backends 表直接存 AK/SK。

#### Scenario: aksk 模式必填凭据

**WHEN** `SaveStateBackend(access_style=aksk)`

**THEN** `credential_id` MUST 非空；缺失返回 `InvalidArgument` 错误。

#### Scenario: oidc/anonymous 模式禁用凭据选择

**WHEN** `SaveStateBackend(access_style=oidc 或 anonymous)`

**THEN** `credential_id` MUST 为空（前端 UI 也禁用凭据 Select）；填了返回 `InvalidArgument`。

#### Scenario: 设为默认

**WHEN** `SaveStateBackend(is_default=true)`

**THEN** 服务端先 UPDATE 其他行 is_default=false（保证全局唯一默认），再写本行 is_default=true。

### Requirement: 执行仓库（infra-repo）引用 git 凭据

infra-repo 配置 MUST 通过 `credential_id` 引用凭据中心（kind=git）的凭据，禁止依赖 env `AETHER_GITEA_TOKEN`。

#### Scenario: 保存 infra-repo 凭据

**WHEN** `SaveWorkspace(remote_url, default_branch, credential_id)`

**THEN** 写入 `workspaces` 表 credential_id 列；后续 WorkspaceManager.Clone 通过 CredentialResolver.ResolveGit 解析明文传 CloneAuth。

> **MVP 范围说明（2026-07-30）**：`workspaces.credential_id` 列已落库（migration 017）且 `SaveWorkspace` RPC 正确写入；但 `WorkspaceManager` 整体尚未在 wire 中接入（`wire_gen.go` 传 `nil` pipeline），所以"下一次 Clone 用新凭据"这一步的实际生效依赖 W2-08 orchestrator 落地。spec 声明的契约是 W2-08 接入后 MUST 满足的，不是当前 MVP 已交付的。

#### Scenario: 改 URL 后立即可用

**WHEN** Admin 改了 remote_url 并选了新凭据保存

**THEN** 下一次 Clone 用新凭据，无 401（消除"token 卡 env 改不动"的旧问题）。

> **MVP 范围说明**：同上，依赖 W2-08。当前 Admin 改 URL + 凭据立即落库；执行环节 W2-08 接入后生效。

### Requirement: 模块源仓库预设

平台 MUST 维护 `module_sources` 表存储模块源预设（git_url + 默认分支 + 关联 git 凭据 + is_default），让模块注册页能下拉选择。

#### Scenario: 列出模块源供注册页下拉

**WHEN** 模块注册页加载

**THEN** 调用 `ListModuleSources` 拿到 [{name, git_url, default_branch, credential_id, is_default}]，AutoComplete 选项显示 "name (git_url)"；选中后表单自动填 git_url + credential_id。

#### Scenario: 唯一默认

**WHEN** `SaveModuleSource(is_default=true)`

**THEN** 服务端先清其他行 is_default，再写本行；保证全局最多一个默认。

#### Scenario: 公开仓库无需凭据

**WHEN** 模块源 credential_id=NULL（公开仓库）

**THEN** 注册该源下的模块时 CloneAuth=nil，走匿名 HTTPS clone。

### Requirement: RBAC 全覆盖

所有 Admin 后端/凭据/团队 RPC MUST 经过 Connect 拦截器链（Auth + RBAC + Audit + RateLimit），禁止走裸 gin REST。

#### Scenario: bootstrap admin 全部放行

**WHEN** role=admin scope=platform 的 subject 调用任何 Admin RPC

**THEN** RBAC short-circuit 放行（EvaluateRBAC 平台 admin 通配）。

#### Scenario: 无 binding 拒绝

**WHEN** 无任何 role_binding 的 subject 调用 Admin RPC

**THEN** 返回 `PermissionDenied`，audit_logs 记录拒绝事件。

### Requirement: 团队管理真接口

Admin 团队管理 MUST 通过 `CreateTeam / ListTeams` RPC 落库（teams 表），禁止只改前端本地 state。

#### Scenario: 创建团队

**WHEN** `CreateTeam(name, display_name)`

**THEN** 写入 teams 表，返回 `Team{id, name, display_name}`；后续 ListTeams 看到新团队。

#### Scenario: 模块注册团队下拉

**WHEN** 模块注册页 / PublishCatalogItem 加载

**THEN** 团队下拉从 `ListTeams` 真实拉取（替换 hardcoded 三项），显示 display_name，值为 id。

### Requirement: 旧 gin admin REST 移除

平台 MUST 移除 `server/api/http/admin.go` 和 `server/internal/server/server.go` 里 `/admin/` gin 挂载，所有 Admin 操作统一走 Connect-RPC。

#### Scenario: 旧端点 404

**WHEN** 客户端 POST `/admin/state-backends`（旧 gin 路由）

**THEN** 返回 404（路由已移除）。

#### Scenario: 新端点经 RBAC

**WHEN** 客户端调用 `/api/aether.platform.v1.admin.AdminService/SaveStateBackend`

**THEN** 经过 ConnectAuth + ConnectRBAC + ConnectAudit + ConnectRateLimit 完整链。
