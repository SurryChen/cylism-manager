# Tasks

## 1. 基线清理与文档

- [x] 1.1 在文档和路由注释中把现有三类能力标记为待收敛：项目归属迁移下线、复制应用下线、旧环境复制下线；新增本变更设计文档为唯一需求来源。
- [x] 1.2 编写单元测试固定当前迁移引擎的既有行为（维护模式资源准备、证书、Ingress 切换、取消/恢复、域名移动），作为重构基线。

## 2. 移除管理归属模型

- [x] 2.1 将 `applications.management_project_id` 回填清空并删除模型字段；`Application.ProjectID` 与 `Environment.ProjectID` 增加一致性约束/测试，工作区、应用列表、项目删除保护、产品生命周期和发布查询统一改用 `project_id`。
- [x] 2.2 删除 `project-transfer` 接口、`TransferApplicationProject`、`ListApplicationTransferProjects`、迁入应用/迁入环境 DTO 与前端入口；工作区只按当前项目环境展示应用；补充历史 transferred 数据回填测试。
- [x] 2.3 用 `go test`、`npm test` 覆盖工作区/项目/发布/产品关联在清理后的行为，确认旧“迁入应用”回到实际运行项目。

## 3. 迁移任务模型与查询

- [x] 3.1 设计并实现 `ApplicationMigration` 持久任务/历史表与 store 方法：单应用单活跃任务约束、阶段 CAS、revision、计划/预检快照、历史查询、失败详情、清理状态；删除或替换 `ApplicationNamespaceMaintenance` 的单行删除语义。
- [x] 3.2 实现旧 `application_namespace_maintenances` 活跃检查点到新表的兼容导入/续传适配，并保证旧并行任务只能继续/取消；编写迁移与重启恢复测试。
- [ ] 3.3 添加执行器幂等与租约/CAS 测试，确保多副本并发动作只有一个推进者。

## 4. 目标解析与预检

- [x] 4.1 放开目标环境限定：按环境 ID 解析目标项目/环境，校验目标项目属主、未归档、同集群、不同命名空间、无同名应用/迁移占用；修复域名规划与接管条件中 `target.ProjectID == 当前归属项目` 的假设。
- [x] 4.2 实现结构化预检接口与 service：源/目标快照、发布会话/任务并发、镜像仓库授权、域名独占约束、模式资格、资源复制清单（含 projected volume、imagePullSecrets）、保持不变项与 blocker/warning 代码；返回 `preflight_token` 并在创建任务时校验。
- [ ] 4.3 补齐 domain/namespace/registry/共享资源/无成功发布/活跃发布等预检测试，覆盖跨项目场景。

## 5. 统一迁移引擎

- [x] 5.1 将维护窗口与并行模式合并为一个计划/准备/启动/切换/接管引擎：两者共用自动 ConfigMap/Secret/TLS/Ingress 准备；维护模式在启动前停止源并复制本地卷，并行模式跳过停止源但校验并行资格。
- [ ] 5.2 扩展资源复制：支持 projected volume 引用，保留 Secret 类型/数据/immutable，处理目标同名占用/复用规则，记录源资源身份（kind/name/UID）与共享告警；补齐 K8s fake 测试。
- [x] 5.3 实现 `prepare/start/switch` 异步动作与状态推进、失败详情、切流失败自动回滚源入口、`restore` 的条件限制，以及 `routed` 阶段状态检查；退役 `StageApplicationNamespace` 快速路径或仅保留兼容封装。
- [x] 5.4 实现接管事务：`routed` 显式确认、源缩 0（并行模式）、应用项目/环境条件更新、ManagedDomain 环境/命名空间更新、IntegrationSession 吊销、审计与任务完成；失败保持可重试；补事务/并发测试。

## 6. 并发、回调与清理

- [x] 6.1 在创建迁移任务与所有发布入口（手动发布、webhook、重试、回滚、重启、工作负载类型变更）加入数据库层互斥与 409 `application_migration_active`；webhook 在消耗 nonce 前检查；补并发测试。
- [x] 6.2 实现迁移历史与旧资源清单：记录源资源身份、`cleanup/preview` 逐项判定（UID、归属标签、引用检查）、确认清理、部分失败重试；确保永不删除 Namespace，补安全测试。
- [ ] 6.3 实现反向迁移复用同一入口并验证清理前后两种回迁路径。

## 7. API 与前端重设计

- [x] 7.1 新增迁移 options/preflight/migrations/动作/清理 API 路由与 DTO；旧 `namespace-move` 仅保留兼容续传读取，随后下线；删除 `copy`/`project-transfer`/环境 `copy` 路由。
- [x] 7.2 重做应用详情：单「迁移应用」入口、运行位置展示、迁移中状态；重做迁移弹窗为目标项目+环境选择、预检清单、模式选择、阶段时间线（准备/开始/恢复/取消/切换/接管）、结果与清理入口；更新 `Applications.vue` 操作菜单。
- [x] 7.3 移除工作区「从其他环境复制应用」、`ApplicationCopyDialog`、迁入应用区块/迁入环境选择、`LegacyEnvironmentMovePanel`；删除对应前端 API 与测试。
- [x] 7.4 更新 `docs/application-delivery/product-lifecycle.md`、`projects-and-environments.md` 及截图说明，统一术语并删除旧两步迁移/复制应用描述。

## 8. 删除旧实现与兼容收尾

- [ ] 8.1 活跃旧任务清零后删除 `environment_copy*`、`application_copy*`、`project_transfer*` 及旧检查点表；清理废弃 K8s 函数和测试。
- [ ] 8.2 对受影响接口/权限/审计做回归：仅有属主可操作、目标项目属主一致、迁移操作记录操作者/时间/版本/源目标。

## 9. 验证

- [x] 9.1 运行后端受影响包测试与全量 `go test ./...`、`go vet`（或仓库既有检查）；运行前端 `npm --prefix web test -- --run`、`npm --prefix web run build`。
- [ ] 9.2 用 fake K8s/服务测试覆盖验收场景：同项目换环境、跨项目一步迁移、证书未就绪、目标命名空间冲突、目标 Pod 不就绪、迁移中自动发布返回 409、取消清理目标、切流失败恢复源、接管后旧资源预览与安全清理、反向迁移。
