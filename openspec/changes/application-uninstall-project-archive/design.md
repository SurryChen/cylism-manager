# Design

## 1. 状态模型

- `Application.UninstalledAt` 记录最近一次成功卸载时间。`CreateRelease` 在同一事务内清空该字段，使重新发布自然成为重新部署。
- `Product.ArchivedAt` 记录归档时间。阶段恢复非 `archived` 时清空。
- 卸载和归档的持久化操作在执行前重新检查活动发布、命名空间迁移和数据库任务锁，避免只依赖前端状态。

## 2. Kubernetes 卸载范围

卸载仅处理带有 `app.kubernetes.io/managed-by=cylism-manager` 且 `app.kubernetes.io/name=<应用名>`（兼容旧资源空应用名标签，但只按精确资源名查找）的资源：

- `Deployment`、`StatefulSet`、`Service`、`Ingress`、`ConfigMap`（`<name>-config`）、Opaque `Secret`（`<name>-secret`）和 cert-manager `Certificate`（`<name>-tls`）。
- Ingress 同时检查应用环境命名空间与跨环境入口命名空间。
- 不删除共享镜像拉取 Secret、托管域名共享证书、基础设施资源或非平台管理资源。
- 数据卷从模板、历史发布快照和当前工作负载挂载中收集；仅当 PVC 由平台管理、属于当前环境、非基础设施且非只读时列为可清理对象。

## 3. 接口

- `GET /api/applications/:id/uninstall-preview`：返回阻塞项、待删除资源和可选清理 PVC。
- `POST /api/applications/:id/uninstall`：`cleanup_data` 默认 false；为 true 时必须 `confirm_cleanup_data=true`。执行 Kubernetes 清理后持久化 `uninstalled_at`。
- `GET /api/projects/:projectID/archive-preview`：返回应用卸载状态、阻塞项、可清理 PVC 和集群可用性警告。
- `POST /api/projects/:projectID/archive`：同样使用 `cleanup_data` / `confirm_cleanup_data`。先完成卸载状态检查，必要时清理项目托管 PVC，再归档项目资料。

归档后的项目由存储层拒绝新发布、迁移，API 返回 409；自动发布回调在消费 nonce 前拒绝。卸载后的应用在运行态显示 `uninstalled`，迁移预检给出阻塞提示。

## 4. 前端

- `ApplicationUninstallDialog`：展示资源影响，默认保留数据卷，只有勾选清理并二次确认才能删除；存在阻塞项时禁用提交。
- `ProjectArchiveDialog`：展示每个应用是否已卸载；未全部卸载时阻止归档。数据卷清理同样需要二次确认；集群不可读时禁止清理但保留默认保留数据归档路径。
- 应用详情与工作区操作菜单提供卸载入口；运行态和列表显示已卸载状态。

## 5. 数据清理边界

数据卷清理仅删除列出的平台托管 PVC。数据库实例、库表、账号和外部存储不在清理范围，避免把应用卸载误当作数据库销毁。项目归档后仍保留资料、版本、发布记录和关联信息用于审计。
