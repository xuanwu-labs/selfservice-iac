# Capability: admin-git-sources（Git 仓库一步录入）

> ADDED Requirements

Git 仓库 = URL + 访问凭证，一次录好。模块注册页下拉选择即继承凭据（Delegation），用户永远不直接操作"凭据"。

## ADDED Requirements

### Requirement: Git 仓库一步录入

平台 MUST 允许在单一表单中同时录入 Git 仓库 URL + 访问凭证（token），后端 MUST 自动加密存 credentials(kind=git) 并关联到 module_source，MUST NOT 要求用户先在单独的"凭据"Tab 录入再回来关联。

#### Scenario: 添加私有 Git 仓库

**WHEN** Admin 通过 `SaveModuleSource(name, git_url, token_username, token)` 提交且 token 非空

**THEN** 后端用 AES-GCM 加密 token 存入 credentials(kind=git, name="src:<name>")，关联到新建的 module_source.credential_id；响应 module_source 不含 token。

#### Scenario: 公开仓库无需凭证

**WHEN** `SaveModuleSource` 提交且 token 与 credential_id 均空

**THEN** module_source.credential_id 为 NULL（公开仓库语义）。

#### Scenario: 编辑时留空保留原凭证

**WHEN** 编辑现有 Git 仓库且 token 字段留空

**THEN** 后端保留原 credential_id（不删除、不覆盖），允许只改 URL/分支。

### Requirement: 模块注册继承仓库凭证

模块注册页 MUST NOT 暴露独立的"Git 凭据"字段；MUST 从所选 Git 仓库预设自动继承 credential_id。

#### Scenario: 选预设仓库自动用其凭证

**WHEN** 操作员在模块注册页 Git 源 AutoComplete 选中一个预设仓库

**THEN** 前端读取该仓库的 credential_id 作为 registerModule 的 x-git-credential-id 头；界面显示"已自动使用仓库凭证"，无凭据字段。

#### Scenario: 手动输入私有 URL 引导录入

**WHEN** 操作员手动输入一个不在预设列表的 git URL 且需要私有访问

**THEN** 界面提示"请先到管理设置 → Git 仓库 录入源+token"，不直接支持 inline token（避免凭据散落在注册流程）。

### Requirement: Infra-repo 同样支持 inline token

执行仓库（infra-repo）配置 MUST 支持 inline token 录入（与 Git 仓库同形态）。

#### Scenario: 保存 infra-repo with token

**WHEN** `SaveWorkspace(remote_url, token)` 且 token 非空

**THEN** 后端建/更新 credentials(kind=git, name="workspace:<name>") 并关联到 workspaces.credential_id。

### Requirement: 凭据命名约定

平台 MUST 为 inline 创建的凭据使用可预测的命名约定，便于审计和去重。

#### Scenario: Git 仓库凭据命名

**WHEN** SaveModuleSource 创建 inline 凭据

**THEN** 凭据 name 为 `src:<module_source_name>`，credential_type 为 `https_token`。

#### Scenario: 重复保存同一仓库

**WHEN** 同一 Git 仓库被多次保存（不同 token）

**THEN** upsertInlineCredential 找到现有 `src:<name>` 行 → UpdateSecret 覆盖，不创建重复行。
