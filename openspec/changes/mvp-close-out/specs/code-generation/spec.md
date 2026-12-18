## ADDED Requirements

### Requirement: 敏感变量只留声明

codegen MUST 以模块契约的 `sensitive` 标记为唯一判据处理敏感变量，MUST NOT 把用户填写的值作为字面值写入任何生成文件。根变量声明只允许带出一种默认值：契约里的空串（表示"未设置"）。敏感变量的契约默认值不是空串时 MUST 让生成失败并说明原因（错误只报变量名，不回显默认值），不得写成字面值。模块调用里的敏感参数 MUST 写成 `var.<name>`，并 MUST 在栈的根模块生成对应的 `variable "<name>"` 声明（`sensitive = true`）。是否提供过值不影响生成结果。写入 `resolved_params_json` 的溯源快照里，敏感变量的值 MUST 是固定占位 `<secret>`。契约里按实例区分的敏感字段（map 基数）MUST 让生成失败并说明原因，不得降级为字面值。

#### Scenario: 敏感参数转接为根变量

- **WHEN** 模块契约里 `password` 标记 `sensitive = true`，用户填写了 `password`
- **THEN** 生成的 main.tf 中模块块为 `password = var.password`
- **AND** 根模块含 `variable "password"` 声明且 `sensitive = true`
- **AND** 任何生成文件都不含用户填写的值

#### Scenario: 未填写敏感变量

- **WHEN** 模块契约里 `password` 标记 `sensitive = true` 且默认值为空串，用户没有填写
- **THEN** 生成结果与填写时相同（参数仍为 `var.password`），只是执行期不注入该变量
- **AND** 根变量声明带 `default = ""`
- **AND** terraform 取模块的默认值

#### Scenario: 敏感变量的契约默认值非空

- **WHEN** 模块契约里 `password` 标记 `sensitive = true` 且默认值不是空串
- **THEN** 生成失败，错误指明变量名且不含默认值
- **AND** 不产出任何生成文件

#### Scenario: 溯源快照不回显

- **WHEN** 生成阶段写入 `resolved_params_json`
- **THEN** `form_values` 里敏感变量的值为 `<secret>`
- **AND** 非敏感变量的值照常记录

#### Scenario: 按实例区分的敏感字段

- **WHEN** 目录项基数为 map，且某个敏感变量出现在按实例区分的字段里
- **THEN** codegen 返回错误，说明暂不支持按实例区分的敏感字段
- **AND** 不产出任何文件
