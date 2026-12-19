# admin-credentials Specification

## Purpose
TBD - created by archiving change w5-admin-credentials. Update Purpose after archive.
## Requirements
### Requirement: 统一凭据表

平台 MUST 维护一个统一 `credentials` 表作为所有外部访问密钥（git/state/cloud/registry）的单一真相源，禁止在其他表（state_backends / workspaces / modules）直接存密钥明文或 env 变量名。

#### Scenario: 新增 git 凭据

**WHEN** Admin 通过 `CreateCredential(kind=git, name, credential_type, target_host, username, secret)` 创建凭据

**THEN** 服务端用 AES-256-GCM（AAD=kind|name）加密 secret 后写入 `credentials.secret_blob`，明文不落库；响应返回 `Credential{id, kind, name, ..., has_secret=true}`，**不含 secret 字段**。

#### Scenario: 新增 state 凭据

**WHEN** Admin 通过 `CreateCredential(kind=state, credential_type=aksk, target_host, username=AccessKey, secret=SecretKey)` 创建凭据

**THEN** 服务端加密 SecretKey 后写入；AK 存 username 列（可明文，是公开标识），SK 加密存 secret_blob。

#### Scenario: 名称冲突拒绝

**WHEN** `CreateCredential` 的 (kind, name) 已存在

**THEN** 返回 `AlreadyExists` 错误（UNIQUE 约束触发）。

### Requirement: 明文永不外泄

平台 MUST NOT 通过任何 API、日志、错误消息返回凭据明文。

#### Scenario: List 不返回明文

**WHEN** 调用 `ListCredentials` 或 `GetCredential`

**THEN** 响应中每条凭据只有 `has_secret: bool` 字段，**绝不包含 secret/secret_blob/明文字段**。

#### Scenario: 测试失败不泄露 secret

**WHEN** `TestCredential` 因 401 失败

**THEN** 返回 `TestResult{ok=false, message="authentication failed"}`，message 不含 token 片段。

#### Scenario: 日志不记录明文

**WHEN** 任何凭据相关操作（Create/Resolve/Test）发生

**THEN** structured log / audit entry / error stack 都不含 secret 字段值。

### Requirement: 测试连接

平台 MUST 提供凭据测试接口，在录入后即时验证可用性。

#### Scenario: git 凭据测试成功

**WHEN** 调用 `TestCredential(credential_id)` 且 kind=git

**THEN** 服务端解密明文 → 用明文执行 `git ls-remote <一个已知 URL>`（10s 超时）→ 返回 `TestResult{ok=true, latency_ms, message="ok"}`，并 `TouchLastUsed`。

#### Scenario: state 凭据测试超时

**WHEN** `TestCredential` 调用 S3 HeadBucket 超过 10s

**THEN** 返回 `TestResult{ok=false, message="timeout"}`，不阻塞服务。

### Requirement: AES-GCM SecretStore（MVP fallback）

MVP MUST 用 AES-256-GCM 内嵌 SecretStore 作为密文存储 fallback（docs/06 §2 + docs/06a Day-0 前置项"平台内嵌 secret store 至少一种可用"）；Phase 2 平滑迁移到 Vault/KMS（secret_ref 列预留）。

#### Scenario: 密钥来自环境变量

**WHEN** 启动时 `AETHER_SECRET_KEY` 环境变量（base64 编码 32 字节）存在

**THEN** SecretStore 用该密钥加解密。

#### Scenario: 密钥缺失 fallback

**WHEN** 启动时 `AETHER_SECRET_KEY` 缺失

**THEN** SecretStore 随机生成 32 字节密钥 + 打印 WARN 日志（dev only）；旧密文解不开但服务可启动。

#### Scenario: AAD 防重放

**WHEN** 攻击者把 git 凭据的 secret_blob 拷贝到 state 凭据行重放

**THEN** `Decrypt(blob, aad="state|<name>")` 因 AAD mismatch 失败（GCM tag 校验不过）。

### Requirement: 删除凭据

平台 MUST 拒绝删除仍被 state_backends / workspaces / modules / module_sources 引用的凭据，并 MUST 在删除未被引用的凭据成功后写审计日志。

#### Scenario: 删除未被引用的凭据

**WHEN** 调用 `DeleteCredential(credential_id)` 且该凭据未被 state_backends/workspaces/modules/module_sources 引用

**THEN** 物理删除该行；审计日志记录。

#### Scenario: 删除被引用的凭据拒绝

**WHEN** 调用 `DeleteCredential` 且该凭据被 FK 引用（如某 state_backend.credential_id 指向它）

**THEN** 返回 `FailedPrecondition` 错误，提示需先解除引用。

