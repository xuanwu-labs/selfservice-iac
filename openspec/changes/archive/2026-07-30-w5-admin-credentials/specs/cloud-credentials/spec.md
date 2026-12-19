# Capability: cloud-credentials（云账号与凭据管理）

> ADDED Requirements

本次变更把 doc 06 §4a 设计的"统一 `credentials` 表（kind=git|state|cloud|registry）"从 W2 提案提升为 **MVP 已落地**。原 spec/16（在 iac-self-service-platform change 内）只覆盖云凭据三层模型；本次首次发布 cloud-credentials capability 到主 specs/，已合并原三层模型 + 新增 git/state 凭据中心 + AES-GCM fallback + 注入路径改 CloneAuth。

## ADDED Requirements

### Requirement: 凭据注入 Executor（不入 git/日志/codegen）

平台 MUST 通过显式 `CloneAuth` 参数注入 git 凭据（per-call），MUST NOT 使用全局 env 变量（`os.Setenv("GIT_TOKEN")`）做凭据注入（race-prone）。云凭据路径（kind=cloud）仍按 D23 走占位符 + env 注入子进程，本变更不动。

**变更内容**：注入路径从"env var (GIT_TOKEN/GIT_SSH_COMMAND)"升级为"显式 CloneAuth 参数 + CredentialResolver"，消除全局可变 env（race-prone）。

#### Scenario: git 凭据通过 CloneAuth 注入（新）

**WHEN** RegistryService.RegisterModule 或 WorkspaceManager.Clone 需要私有 git 访问

**THEN** 通过 `CredentialResolver.ResolveGit(credential_id)` 解密明文 → 构造 `git.CloneAuth{Username, Password, SSHKey}` → 传给 `GitProvider.Clone(ctx, url, ref, dest, auth)`；**禁止**用 `os.Setenv("GIT_TOKEN")` 全局注入。

#### Scenario: 并发注册不同凭据模块无串扰（新）

**WHEN** 两个并发 RegisterModule 调用使用不同 git_credential_id

**THEN** 各自 CloneAuth 独立，无 env 串扰（修复旧 os.Setenv race bug）。

#### Scenario: 敏感字段占位符填充（保留）

**WHEN** Executor 执行 terraform apply

**THEN** 云凭据（kind=cloud）仍按 D23 走占位符 + env 注入子进程；本变更不动云凭据路径。

### Requirement: 统一 credentials 表（新增子项）

平台 MUST 维护统一 `credentials` 表（kind ∈ cloud|git|state|registry）作为所有外部访问密钥的唯一真相源；MUST NOT 在 state_backends/workspaces/modules 表直接存密钥明文。MVP MUST 用 AES-256-GCM 内嵌 SecretStore 作为密文存储 fallback。

**变更内容**：原 spec/16 只设计 cloud_credentials；本次落地统一 `credentials` 表（kind=cloud|git|state|registry），MVP 用 AES-GCM 内嵌 SecretStore fallback。

#### Scenario: 统一表存所有外部访问密钥（新）

**WHEN** 平台需要存储 git/state/cloud/registry 任一类凭据

**THEN** 统一写入 `credentials` 表，用 `kind` 区分；不在 state_backends/workspaces/modules 表直接存密钥明文。

#### Scenario: AES-GCM fallback（新）

**WHEN** MVP 无 Vault/KMS

**THEN** secret_blob 用 AES-256-GCM 加密（AAD=kind|name），密钥来自 `AETHER_SECRET_KEY`；Phase 2 切换到 Vault 时只改注入路径，schema 不动（secret_ref 列预留）。

#### Scenario: 明文永不外泄（新）

**WHEN** 任何凭据 List/Get/Test API

**THEN** 响应只有 `has_secret: bool`，不含 secret/secret_blob 字段；日志/error 不含明文。

### Requirement: 云账号与凭据管理界面（扩展）

Admin 凭据管理界面 MUST 遵循 Apple HIG 委派原则：所有需要凭据的入口（State 后端 / infra-repo / 模块源）MUST 从凭据中心下拉选择，MUST NOT 在本地重复录入。测试连接按钮 MUST 调用真实探测（git ls-remote / S3 HeadBucket），MUST NOT 用 setTimeout 伪造。

**变更内容**：原 spec/16 描述"运维查看凭据列表"；本次扩展为 Apple HIG 两 Tab IA（凭据 + 后端），所有需要凭据的入口（State 后端 / infra-repo / 模块源）从凭据中心委派下拉，不在本地重复录入。

#### Scenario: 凭据中心统一录入（新）

**WHEN** Admin 录入 git token 或 state AK/SK

**THEN** 在"管理设置 → 凭据"Tab 录入一次，所有后续入口（模块注册 / State 后端 / infra-repo）下拉选择，禁止重复录入。

#### Scenario: 测试连接即时反馈（新）

**WHEN** Admin 添加凭据后点击"测试"

**THEN** 真实调用 git ls-remote 或 S3 HeadBucket，行内显示 ok/latency，禁止伪造 setTimeout。
