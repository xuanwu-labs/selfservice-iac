# web-frontend Specification

## Purpose
TBD - created by archiving change w5-web-frontend. Update Purpose after archive.
## Requirements
### Requirement: React + Ant Design 前端应用

平台 MUST 在 `web/` 目录实现 React 前端应用（Vite + React 19 + TypeScript + Ant Design 6）。通过 Connect-ES + TanStack Query 调用后端 API，RJSF 动态渲染表单，go:embed 单二进制部署。

资源清单 MUST 为每一行提供"详情"入口，展示该栈的输出值（敏感值显示为已隐藏）、资源清单、最近一次工单与代码 commit；尚未采集时显示"暂无"。注册表单的版本字段 MUST 既支持从远端分支 / 标签中选择，也支持手动输入任意 Git ref，提交值不含下拉项的装饰前缀。

#### Scenario: 服务目录页面

- **WHEN** 用户打开服务目录页面
- **THEN** TanStack Query 调 CatalogService.ListItems 获取资源列表
- **AND** Ant Design Table 渲染（名称/分类/层级/团队/状态）
- **AND** 点"申请"打开 RJSF 动态表单弹窗

#### Scenario: RJSF 动态表单

- **WHEN** 用户点击"申请 RDS MySQL"
- **THEN** 获取 catalog_item.form_schema_json
- **AND** RJSF 自动渲染表单（instance_type/ttl 暴露，secret_key/vswitch_id 隐藏）
- **AND** 用户填写后提交 → LifecycleService.CreateRequest

#### Scenario: 工单列表轮询

- **WHEN** 用户在"我的工单"页面
- **THEN** TanStack Query 每 5 秒轮询 LifecycleService.ListRequests
- **AND** 状态变化自动更新（pending_approval → applying 等）

#### Scenario: 审批操作

- **WHEN** 审批人在审批中心点击"批准"
- **THEN** 调用 LifecycleService.DecideApproval（decision=approved）
- **AND** 工单状态从 pending_approval → applying

#### Scenario: 资源清单详情

- **WHEN** 用户在资源清单点击某一行的"详情"
- **THEN** 抽屉展示该栈的输出值、资源清单、最近一次工单的链接与代码 commit
- **AND** 标记为敏感的输出显示为已隐藏

#### Scenario: 版本字段手动输入

- **WHEN** 远端分支 / 标签拉取失败，或用户需要填写 commit SHA
- **THEN** 用户可以直接输入任意 Git ref
- **AND** 提交值不含下拉项的装饰前缀（如分支、标签图标）

### Requirement: go:embed 单二进制部署

平台 MUST 通过 go:embed 将前端构建产物（web/dist/）嵌入 Go 二进制。单一二进制同时 serve API + 前端。

#### Scenario: 单二进制部署

- **WHEN** `cd web && npm run build` → `go build`
- **THEN** 生成的二进制包含前端静态资源
- **AND** 浏览器访问 / 返回前端 SPA
- **AND** 浏览器访问 /api/ 走 Connect-RPC API

### Requirement: 敏感字段不显示明文

申请表单里以密码控件（`ui:widget` 为 `password`）声明的字段 MUST 以密码框录入。工单详情展示表单值时，这类字段 MUST 显示为"已隐藏"，界面不得出现明文。

#### Scenario: 密码框录入

- **WHEN** 申请表单包含以密码控件声明的 `password` 字段
- **THEN** 输入内容以掩码显示

#### Scenario: 详情页不回显

- **WHEN** 用户打开一个填写过密码的工单详情
- **THEN** `password` 一栏显示"已隐藏"

