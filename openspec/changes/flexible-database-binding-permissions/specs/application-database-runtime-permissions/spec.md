# application-database-runtime-permissions

## Requirements

### Requirement: 附加数据库自由组合运行权限

系统 SHALL 允许为附加数据库选择查询 `SELECT`、新增 `INSERT`、更新 `UPDATE`、删除 `DELETE` 的任意非空组合。

#### Scenario: 保存自定义权限组合
- **WHEN** 用户为附加数据库选择查询和删除，不选择新增与更新
- **THEN** 绑定保存的权限集合为 `SELECT` 与 `DELETE`

#### Scenario: 拒绝空权限或未知权限
- **WHEN** 请求没有选择任何操作权限或包含不在四项运行权限内的名称
- **THEN** 系统拒绝保存并说明权限无效

### Requirement: 附加数据库显式授权范围

系统 SHALL 支持整库授权和指定表授权；新建数据库固定整库授权，指定表授权必须提供至少一张已有数据表。

#### Scenario: 整库授权
- **WHEN** 用户选择整库授权并选择任意非空权限集合
- **THEN** 系统保存 `access_scope=database` 且不携带表清单

#### Scenario: 指定表授权缺少表名
- **WHEN** 用户选择指定表授权但没有填写数据表
- **THEN** 系统拒绝保存并提示填写要授权的数据表

### Requirement: 兼容旧绑定

系统 SHALL 继续读取旧绑定的 `access_mode` 与 `allow_delete` 并映射为等价权限集合。

#### Scenario: 读取旧只读绑定
- **WHEN** 旧绑定的 `access_mode` 为 `read_only`
- **THEN** 界面和执行逻辑将其视为查询权限

#### Scenario: 读取旧运行读写绑定
- **WHEN** 旧绑定的 `access_mode` 为 `read_write` 且未开启删除
- **THEN** 界面和执行逻辑将其视为查询、新增、更新

### Requirement: 授权差异同步与校验

数据库任务 SHALL 只管理目标数据库上的运行权限，不授予 DDL 权限。开启同步时，已有账号 SHALL 按目标权限与当前授权的差异执行 `GRANT` 和 `REVOKE`；关闭同步时，已有账号必须精确满足所选权限和范围。

#### Scenario: 已有账号含多余权限
- **WHEN** 已有账号在目标库拥有请求之外的运行权限且开启同步
- **THEN** 系统回收多余权限并补齐缺少权限，随后重新校验

#### Scenario: 整库与指定表范围切换
- **WHEN** 已有账号从整库授权改为指定表授权（或反向切换）且开启同步
- **THEN** 系统先回收旧范围的运行权限，再按目标范围授予所需权限

#### Scenario: 关闭自动同步
- **WHEN** 已有账号在所选范围内拥有多余权限且关闭同步
- **THEN** 系统拒绝校验并提示收敛权限或使用专用账号

#### Scenario: 非运行权限不自动改写
- **WHEN** 已有账号在目标库带有 DDL 权限或在其他数据库有授权
- **THEN** 系统拒绝自动同步，不执行 `REVOKE`

#### Scenario: 指定表范围授予权限
- **WHEN** 用户选择表 `players` 并选择查询与删除
- **THEN** 系统只授予 `players` 上的 `SELECT` 与 `DELETE`，且校验 `players` 存在
