# Design

## 1. 产品模型

应用只有一个运行位置：

```
Project (归属与授权边界)
  └── Environment (集群 + 命名空间)
        └── Application (运行在这里)
```

- `Application.EnvironmentID` 是运行位置的唯一事实来源，`Application.ProjectID` 是等于 `Environment.ProjectID` 的冗余列，由创建、迁移接管和数据库约束保持一致；代码中不再存在“管理项目”。
- 应用配置按应用 ID 归属，不随环境复制：上线模板、模板敏感值、受管文件、发布历史、数据库绑定、入口/托管域名、自动发布回调、能力标签。迁移只改变运行位置。
- 运行资源属于环境命名空间：Deployment/StatefulSet、Service、ConfigMap、Secret、TLS 证书、Ingress、本地卷。迁移在目标命名空间按计划重新创建/复制这些资源。
- 环境命名空间仍由现有环境创建流程决定；迁移不生成或修改命名空间，只使用目标环境已绑定的命名空间。

## 2. 能力取舍

### 2.1 统一为「迁移应用」

- 应用详情唯一迁移主操作为「迁移应用」，替换「迁移到其他项目」和「迁移运行环境」两个按钮。
- 目标先选项目、再选环境；当前项目和其他自有非归档项目都在同一选择器中。目标环境必须与当前环境同集群、命名空间不同且未绑定其他环境。
- 应用的迁移记录、预检、阶段、取消/恢复、接管和旧资源清理都在同一个任务模型内。

### 2.2 删除「迁移到其他项目」

- 移除 `GET/PUT /api/applications/:id/project-transfer`、`TransferApplicationProject`、`ListApplicationTransferProjects`、`management_project_id` 及 `COALESCE(management_project_id, project_id)` 查询。
- 移除工作区的 `transferred_environments`、`TransferredApplications`、「迁入的应用」区块和「查看项目在其他环境运行的应用」入口。
- 数据升级：将所有 `management_project_id` 置空。原“只迁了管理归属”的应用回到实际运行项目，界面如实显示其仍在原项目运行；需要迁移时使用新的「迁移应用」。
- 应用列表、产品生命周期关联、版本部署记录、发布归属、项目删除保护都只按 `application.project_id`/环境项目判断。

### 2.3 删除「从其他环境复制应用」

- 移除工作区工具栏「从其他环境复制应用」、`ApplicationCopyDialog`、`POST /api/applications/:id/copy` 及文档中的“切换到正式环境”旧流程。
- 原因：它创建新应用 ID、丢弃发布历史/域名/数据库绑定/回调，只复制配置草稿，与“迁移”语义相反；保留会持续误导用户。
- 删除旧的「复制环境并切流」：从 UI 移除 `LegacyEnvironmentMovePanel` 及 `/projects/:projectID/environments/:environmentID/copy` 入口；已有活跃旧任务在兼容窗口内只读展示并允许继续/取消，全部结束后删除后端 `environment_copy*` 代码与路由。

## 3. 数据模型

### 3.1 Application

- 删除 `ManagementProjectID` 字段；`ProjectID` 仍保留并强制等于所属环境项目。
- 所有按应用 ID 关联的表不变：模板、受管文件、发布、`DatabaseBinding`、`ApplicationEndpoint`、`ApplicationDeployWebhook`、能力标签等。
- `ManagedDomain.EnvironmentID/Namespace` 在接管事务中随应用一起更新；`ManagedDomain.Hostname` 和 DNS 记录不变。
- `IntegrationSession` 保存了创建时的项目/环境，接管时将其吊销（`revoked_at`），后续 handoff 使用新项目/环境；避免旧会话继续以旧环境签发委托。

### 3.2 ApplicationMigration

用一张持久任务表替代 `application_namespace_maintenances` 的“只保存单条活跃检查点、取消/接管即删除”的模式：

| 字段 | 说明 |
| --- | --- |
| ID | 迁移任务 ID；也是 K8s 资源 marker 的来源 |
| ApplicationID | 应用 ID；同一应用同时只允许一条非终态记录（事务校验 + 部分唯一索引） |
| Source / Target | 项目、环境、集群、命名空间 ID/名称快照 |
| ReleaseID / Version / Image | 迁移所基于的成功发布及固定镜像摘要 |
| Mode | `maintenance`（默认）或 `parallel` |
| Phase | 持久检查点：`preparing`、`prepared`、`stopping`、`starting`、`switching`、`routed`、`restoring`、`canceling` |
| Status | `active`、`completed`、`canceled`、`failed` |
| Plan / Preflight | 预检快照、资源复制清单、证书/入口计划、旧资源身份清单（名称 + UID） |
| Error / Detail | 最近失败原因与恢复提示 |
| OperatorID | 发起人 |
| Timestamps | 开始、更新、完成时间 |
| Cleanup | 旧源资源清理状态（未清理/部分/已清理）与清理记录 |

历史记录永久保留；取消/失败/完成都保留行，供迁移历史和清理页使用。`ApplicationNamespaceMaintenance` 的旧数据通过兼容迁移导入为新表记录并保留原 ID 作为 marker，旧表在活跃任务清零后删除。

## 4. 统一迁移引擎

### 4.1 两种模式

两种模式共用预检、目标资源准备、证书、入口切换、验证、接管和清理，只在“源实例何时停止”和“是否允许并行”上不同：

| 模式 | 流程差异 | 适用条件 |
| --- | --- | --- |
| 维护窗口（默认/推荐） | 预配目标资源时不停止源；确认开始后停止源实例，必要时同步本地卷，再启动目标、验证、切流、接管 | Deployment/StatefulSet；无就绪探针也可人工验证；允许本地卷（需源节点已注册 SSH）；短时中断 |
| 并行验证 | 源实例继续服务，同时在目标启动副本；验证通过后切流，接管时把源实例缩为 0 | 仅 Deployment；单容器、无 initContainer、非特权、无 HostNetwork/HostPID/HostIPC/HostPort、ServiceAccount 仅为 default、无 PVC/Ephemeral/HostPath/CSI 卷、配置 ReadinessProbe、普通 ClusterIP Service；用户必须确认应用可同时运行（数据库、会话、后台任务） |

旧的并行快速路径（`StageApplicationNamespace` 直接复制 Deployment/Service、人工准备 ConfigMap/Secret 与入口、没有持久任务记录）退役。并行模式改为调用同一个迁移引擎：同样自动复制 ConfigMap/Secret/TLS/Ingress，只是跳过“停止源/复制本地卷”阶段。

### 4.2 阶段与可执行动作

```
preparing ──▶ prepared ──▶ stopping ──▶ starting ──▶ switching ──▶ routed ──▶ (adopt) completed
    │            │             │              │             │
    └─ cancel    └─ cancel     └─ restore     └─ restore*   └─ 切流失败自动回滚源入口
```

- `preparing`：创建/同步目标资源，复制静态配置、Secret、镜像拉取凭据、TLS 证书（等待 Ready），创建 0 副本的 target 工作负载和 Service。源继续服务，不创建 target 副本。
- `prepared`：目标静态资源就绪，等待用户确认开始。
- `stopping`（仅维护模式）：源缩为 0 并等待退出；有本地卷时按计划同步到目标节点/卷。失败可恢复源。
- `starting`：目标扩容到计划副本数，等待 Pod Ready、Service Endpoints 与固定镜像摘要一致。源保持停止（维护模式）或继续运行（并行模式）。
- `switching`：目标就绪后切换受管 Ingress/路由；切换前校验目标证书 Ready、端点和路由规则；切流失败自动恢复源路由。
- `routed`：入口已在目标，等待用户通过目标入口验证后显式确认接管。
- 任意动作都带期望阶段/迁移 revision（CAS），防止重复点击和多实例并发推进。
- `restore*`：`starting` 阶段仅在应用未使用本地卷（`len(claims)==0`）时允许恢复；一旦目标可能已经写入数据，只提示继续或人工处理，不自动恢复源。
- `cancel`：仅 `preparing/prepared/canceling` 允许，清理带本任务 marker 的目标资源，源不受影响。
- 迁移任务进入终态前的失败保留原阶段、错误与检查点，允许按当前阶段重试。
- Manager 重启后从数据库阶段继续；后台任务必须幂等且以数据库 CAS/租约选主，不能依赖单进程 `sync.Map` 作为并发权威。

### 4.3 预检

预检为只读同步接口，返回结构化 `blockers[]`（代码 + 文案 + 处理方式）和 `warnings[]`，以及一次性 `preflight_token`；创建任务时 token 必须匹配最新快照。检查项：

- 当前应用状态：当前成功发布 ID/版本/镜像摘要、工作负载类型与副本/就绪状态、当前项目/环境/命名空间/集群、入口与托管域名。
- 目标校验：目标项目属于当前用户且未归档、目标环境属于目标项目并已绑定集群、与源同集群、命名空间与源不同且未绑定其他环境、目标命名空间存在且为 Active（否则提示先同步）、目标环境无同名应用或迁移预占、目标应用名称合法。
- 目标项目镜像仓库授权：当前成功发布所用仓库，以及所有启用模板引用的仓库，必须已授权且启用。
- 并发：不存在进行中的发布、重试、回滚、重启、工作负载类型变更或其他迁移任务。
- 模式资格：按 4.1 计算可用的迁移模式；并行资格不满足时给出原因；维护窗口不满足的条件同样是 blocker。
- 需要复制的资源清单：Pod 引用的 ConfigMap、Secret（含 projected volume 的 sources、env/envFrom、镜像拉取 Secret）、`cert-manager` Certificate/TLS Secret、受管 Ingress、入口/域名绑定。
- 域名约束：域名的全部绑定必须只属于本应用且位于源/目标环境；与其他应用、其他项目或其他环境共享域名直接阻塞并提示单独处理。
- 保持不变项：模板、模板敏感值、受管文件、发布历史、数据库绑定、自动发布回调、能力标签。
- 预计中断说明、回退方式、源资源保留说明、数据库连接需人工确认的提示。

### 4.4 资源复制与生成

统一由 `preparing` 阶段执行，复用现有维护迁移的资源计划/复制能力并补齐缺口：

- ConfigMap/Secret：按 Pod spec 引用复制（data/binaryData/type/immutable 一致），目标同名非本任务资源且不兼容时阻塞；保留来源 UID 与 resourceVersion 供审计。projected volume 的 ConfigMap/Secret 引用必须纳入（当前 `namespaceMoveReferences` 未覆盖）。
- 镜像拉取 Secret：作为 Pod imagePullSecrets 复制；来源 Pod 使用工作负载之外注入的凭据时阻塞。
- TLS/证书：按现有 DNS-01 流程在目标命名空间创建/复用 Certificate，等待 TLS Secret Ready；非 ClusterIssuer 或外部手工证书作为 blocker/人工步骤明确列出。
- Ingress：只处理 Manager 管理的应用 Ingress；源 Ingress 含额外手工路由、默认后端或外部 owner 时阻塞。目标 Ingress 带任务 marker，切流前不承载流量。
- 目标工作负载与 Service：按计划从固定镜像摘要生成，带目标项目/环境标签和任务 marker；标签使用目标项目 ID 而非“迁移后项目”；复制时不得改变源对象。
- 源资源身份在计划中记录（kind/name/namespace/UID），用于接管后的清理与防误删。
- 本地卷：仅维护模式支持本地卷声明复制，依赖源节点已注册 SSH；无法匹配唯一节点/服务器时预检阻塞。
- 复制是一次性快照：预配后源端手动修改 ConfigMap/Secret 不会同步到目标；目标启动后所有发布/受管文件写入使用目标命名空间，源端旧副本仅作回退保留。

### 4.5 接管事务

`adopt` 是唯一提交运行位置变更的操作，必须显式确认并记录操作者、时间、源/目标、版本：

1. 前置校验：任务为 `routed` 且目标仍 Ready、证书 Ready、路由指向目标；源/目标资源未被外部改动；当前发布仍匹配任务记录。
2. 将源工作负载缩为 0（维护模式通常已为 0；并行模式在此统一缩容并等待），确认不再有源 Pod 承载流量；并行模式下若无法停止源则接管失败并保持 `routed`。
3. 单个数据库事务内条件更新：`applications.project_id = target.ProjectID AND environment_id = target.EnvironmentID WHERE id = app.ID AND environment_id = source.EnvironmentID AND project_id = source.ProjectID`；域名 `ManagedDomain.environment_id/namespace` 更新；吊销该应用活跃 `IntegrationSession`；任务标记完成；写审计记录。
4. 事务影响行数不等于 1 或校验失败时整个事务回滚，保持 `routed` 允许重试接管或恢复源路由；应用在数据库中仍属于源项目，不出现半归属状态。
5. 成功后应用只在目标项目工作区出现，后续发布和自动发布回调使用目标环境命名空间；应用 ID、发布历史、模板、数据库绑定、入口和回调地址不变。

### 4.6 发布与并发协调

- 数据库是唯一互斥权威：创建迁移任务的事务内检查无活跃发布；所有发布入口（手动、自动回调、重试、回滚、重启、工作负载类型变更）在同一事务内检查无活跃迁移任务。
- 迁移期间发布返回 HTTP 409，错误码 `application_migration_active`，提示“应用正在迁移，请完成或取消后重试”。自动发布回调在消耗 nonce **之前**检查迁移状态，返回 409；CI 使用新的时间戳/nonce 重试即可。v1 采用拒绝而非排队，避免持久化回调队列、签名重放和顺序处理复杂度（排队作为后续可选增强）。
- 发布记录保留 `ExpectedEnvironmentID` 校验：任务创建时读取的发布/环境与接管时不一致则拒绝，避免发布与接管交叉写入错误命名空间。
- Webhook URL 由应用 ID 决定，迁移后保持不变。
- 现有进程内 `namespaceMaintenanceWorkers` 仅可作为本机去重优化，不再承担正确性；所有状态推进以数据库 CAS 为准。

### 4.7 接管后的旧资源清理

- 迁移历史页展示每条已接管迁移的“旧资源”清单与清理状态。
- 旧资源清单来自计划中记录的源身份（Deployment/StatefulSet、Service、Ingress、ConfigMap、Secret、Certificate，以及对应本地卷声明），清理前以实时读取为准核对 UID 和归属标签，任何不匹配项标为跳过并说明原因。
- 只删除同时满足以下条件的资源：记录在当前任务、位于源命名空间、带 Manager 归属标签且 UID 与记录一致、未被其他应用/入口/工作负载引用（ConfigMap/Secret 被其他 Pod 挂载、Ingress/Certificate 被其他应用绑定则拒绝）。
- `cleanup/preview` 返回将删除/将跳过的逐项清单；确认后执行，单个失败不回滚已删除项，记录结果供重试。
- 永远不因为应用清理而删除 Namespace；Namespace 只由独立的环境/命名空间管理流程处理。
- 清理不可逆。清理后需要迁回时，重新执行一次「迁移应用」（目标为原环境，源资源重新准备）；清理前可随时反向迁移。

### 4.8 API 草案

```
GET  /api/applications/:id/migration-options
POST /api/applications/:id/migrations/preflight
POST /api/applications/:id/migrations
GET  /api/applications/:id/migrations
GET  /api/applications/:id/migrations/:migrationID
POST /api/applications/:id/migrations/:migrationID/prepare
POST /api/applications/:id/migrations/:migrationID/start
POST /api/applications/:id/migrations/:migrationID/switch
POST /api/applications/:id/migrations/:migrationID/adopt
POST /api/applications/:id/migrations/:migrationID/restore
POST /api/applications/:id/migrations/:migrationID/cancel
POST /api/applications/:id/migrations/:migrationID/cleanup/preview
POST /api/applications/:id/migrations/:migrationID/cleanup
```

- 全部动作接收 `expected_phase`（或 `revision`）做乐观并发控制；动作返回最新任务快照；耗时的 `prepare/start/switch/restore/cancel` 异步执行，`adopt/cleanup` 同步事务完成。
- 旧的 `namespace-move`、`project-transfer`、`copy`、环境 `copy` 路由在过渡期仅用于旧任务续传或读取，随后删除。

### 4.9 界面

- 应用详情头部：显示「运行位置：项目 / 环境 / 命名空间」，只保留一个「迁移应用」按钮；迁移中显示阶段 badge，禁用发布等迁移互斥操作。
- 迁移弹窗：
  1. 目标：项目选择 + 同集群环境选择（显示集群、命名空间）；默认展示当前运行位置，禁止选择当前环境。
  2. 预检与方案：分区展示目标校验、模式资格（并行不可用时说明原因）、资源复制清单、域名影响、保持不变项、阻塞项与处理建议；默认维护窗口。
  3. 执行：阶段时间线 + 明确动作按钮（准备目标、开始切换、恢复源实例、取消、切换入口、确认接管），高风险动作需勾选确认。
  4. 结果：显示“已迁移到 项目 / 环境 / 命名空间”，提供旧资源清理入口与迁移历史。
- 工作区：移除迁入应用/迁入环境区块、复制应用按钮和旧迁移续传面板；列表只展示当前项目环境内实际运行的应用。
- 文档：更新 `docs/application-delivery/product-lifecycle.md`、`projects-and-environments.md`，删除“迁移到其他项目不重启”和“从其他环境复制应用切换到正式环境”的旧说明。

## 5. 备选方案与取舍

| 方案 | 结论 | 原因 |
| --- | --- | --- |
| A. 保留「迁移到其他项目」+「迁移运行环境」两步 | 否决 | 中间状态虚假展示运行归属，用户误判 Pod 已迁移；域名/接管逻辑仍假设目标属于当前归属项目，两步耦合难维护 |
| B. 把「从其他环境复制应用」扩展为跨项目，新建应用记录再下线旧应用 | 否决 | 新应用 ID、丢失发布历史/回调/数据库绑定/入口，需要重新配置和下线旧应用，不是迁移；仍保留两套概念 |
| C. 保留 `management_project_id` 字段但隐藏 | 否决 | 查询层仍需 COALESCE 分支，数据存在“归属 ≠ 运行项目”的非法状态；直接回填清空并移除更简单、更符合模型 |
| D. 保留并行快速路径（人工准备资源）和维护窗口两套实现 | 否决 | 行为、预检、发布锁不一致；统一为一套准备/切流引擎，仅保留模式差异 |
| E. 迁移期间自动发布排队到期后自动执行 | v1 暂缓 | 需要持久队列、签名重放与过期策略、顺序执行语义；v1 明确 409 拒绝 + CI 重试，接管后回调不变 |
| F. 迁移完成后立即自动删除旧命名空间或全部旧资源 | 否决 | 共享命名空间中误删风险高，且失去回退窗口；改为可预览、按 UID/引用校验的显式清理 |

## 6. 兼容与迁移步骤

1. 数据回填：清空所有 `applications.management_project_id`（运行项目/环境/命名空间不变），删除模型字段；升级后“迁入的应用”回到实际运行项目，界面诚实展示。
2. 旧迁移检查点：上线时读取 `application_namespace_maintenances` 中仍活跃的记录，导入 `application_migrations` 并保留原 ID 作为 marker/租约依据；提供只读续传与取消，不允许新建旧格式任务；旧并行任务也只能继续/取消，不能新发起。
3. 旧环境复制任务：保留只读检查/继续/取消接口直到活跃任务清零，然后删除 `environment_copy*` 实现与 `LegacyEnvironmentMovePanel`。
4. 前端/API 下线路由：项目归属迁移、应用复制、工作区迁入视图先从前端摘除，接口在一个发布窗口后删除；旧文档同步重写。
5. 发布锁先于迁移入口上线：先让所有发布/重启/回滚路径检查迁移任务，再开放新迁移创建。

## 7. 风险与缓解

| 风险 | 缓解 |
| --- | --- |
| 切流后接管失败造成源/目标不确定 | 接管前把源缩为 0 并校验目标路由；接管事务失败保持 `routed` 可重试/恢复源路由；应用归属只在事务内切换，绝不出现 DB 归属与路由不一致的持久状态 |
| 目标已写库后恢复源导致数据分叉 | 预检/界面明确提示；`starting` 阶段有本地卷时禁止自动恢复；无本地卷也需要用户确认已评估数据影响；回退说明区分入口回退与数据回退 |
| 共享 ConfigMap/Secret/Ingress/域名误删或误迁 | 域名共享直接阻塞；其他资源在预检记录共享/外部维护告警；清理按 UID + 引用检查并逐项预览，默认保留 Namespace |
| 多副本 Manager 并发推进同一任务 | 数据库阶段 CAS + 任务行租约；后台 worker 幂等；移除对进程内 map 的依赖；API 动作带 expected_phase |
| 迁移期间自动发布/人工发布竞争 | 任务创建与发布创建事务互斥；webhook 在消耗 nonce 前返回 409；发布记录校验 `ExpectedEnvironmentID` |
| 现有“迁入应用”用户升级后看到应用回到原项目 | 发布说明与升级检查提示；引导使用「迁移应用」一次完成；不自动猜测目标环境 |
| 旧活跃任务在新模型下中断 | 兼容适配层读取旧检查点继续/取消；上线前先发布只读兼容版本，不删除旧表直到清零 |
| Projected/Secret/证书资源复制遗漏 | 预检枚举 Pod spec 全部引用源（ConfigMap/Secret volume、projected、env/envFrom、imagePullSecrets）；目标创建后逐项校验存在且内容一致；测试覆盖 |
| 资源复制后源端继续手动修改造成漂移 | 文档与界面说明复制是一次性快照；目标启动后以目标命名空间为准；预检记录来源 UID/resourceVersion |
| 大规模移除 `management_project_id` 回归风险 | 先统一查询到 `application.project_id` 并补测试，再删字段；所有工作区/产品/发布查询加回归测试覆盖 transferred 历史数据回填 |

## 8. 后续独立需求（不在本次范围）

- 环境命名空间自定义、空环境修改/重建、删除环境时可选清理空 Namespace、项目名称/slug 解锁。
- 跨集群迁移。
- 独立的应用克隆/草稿复制（新应用 ID）能力。
- 自动发布迁移期间排队并在完成后自动执行。
