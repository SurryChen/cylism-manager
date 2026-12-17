<template>
  <div :class="{ 'workspace-application-details': embeddedInWorkspace }">
    <SectionTabsHeader v-if="!embeddedInWorkspace" class="page-header detail-tabs-header" :title="application?.name || '应用详情'" :tabs="detailTabs" :active-tab="activeTab" @select="standaloneTab = $event">
      <template #title><div class="detail-heading"><div class="detail-context"><PageBackLink :to="backPath">{{ backPath.startsWith('/projects/') ? '返回项目' : '返回工作台' }}</PageBackLink></div><h1 v-if="application || readError" class="page-title">{{ application?.name || '应用详情' }}</h1><div v-else class="detail-title-placeholder" aria-hidden="true"></div></div></template>
      <template #actions><div v-if="application" class="detail-heading-actions"><button class="btn btn-sm" @click="openProjectTransfer">迁移到其他项目</button><button v-if="application.environment?.cluster_id" class="btn btn-sm" @click="openNamespaceMove">迁移运行环境</button><button class="btn btn-sm" aria-label="应用设置" @click="openApplicationSettings"><Settings :size="14" />应用设置</button></div></template>
    </SectionTabsHeader>
    <div v-if="readError" data-testid="application-detail-read-error" class="k8s-banner k8s-banner-warn section-gap">{{ readError }}</div>
    <EmptyState v-else-if="embeddedInWorkspace && !application" variant="loading" message="正在读取应用..." />

    <ApplicationRuntime v-if="application && activeTab === 'runtime' && application.environment?.cluster_id" :application-id="applicationID" :cluster-id="application.environment.cluster_id" :releases="runtimeReleases" :embedded="embeddedInWorkspace">
      <template #actions><button class="btn btn-sm" :disabled="restarting || !releasesTotal" @click="openRestartConfirmation"><RefreshCw :size="14" :class="{ 'is-spinning': restarting }" />{{ restarting ? '重启中...' : '重启应用' }}</button></template>
    </ApplicationRuntime>
    <EmptyState v-else-if="application && activeTab === 'runtime'" message="当前环境尚未绑定集群" />

    <component :is="panelComponent" v-show="activeTab === 'config' && application" v-bind="panelProps" class="detail-tab-card detail-config-card">

    <section v-if="application" class="detail-section template-section">
      <div class="section-heading">
        <div><h2>上线模板</h2><p>保存模板后，发布或滚动重启应用以生效。</p></div>
        <div class="detail-heading-actions">
          <button class="btn btn-sm" type="button" @click="openWebhookSettings">自动发布设置</button>
          <button class="btn btn-sm btn-primary" type="button" @click="openTemplateEditor()">新建模板</button>
        </div>
      </div>
      <div v-if="templates.length" class="table-wrap detail-table-wrap">
        <DataTable class="template-table data-table--nowrap">
          <thead><tr><th class="template-name-column">模板</th><th>镜像与版本</th><th class="template-runtime-column">运行配置</th><TableActionCell header /></tr></thead>
          <tbody>
            <tr v-for="template in templates" :key="template.id">
              <td>
                <div class="template-cell-content">
                  <OverflowTooltip class="cell-primary" :text="template.name" />
                  <span class="badge" :class="template.enabled ? 'badge-online' : 'badge-offline'">{{ template.enabled ? template.is_default ? '默认' : '启用' : '停用' }}</span>
                  <OverflowTooltip v-if="template.database_binding || template.description" class="cell-secondary template-note" :text="template.database_binding ? templateDatabaseBindingLabel(template) : template.description" />
                </div>
              </td>
              <td>
                <div class="template-cell-content">
                  <OverflowTooltip :text="template.spec.image || '-'" />
                  <OverflowTooltip class="cell-secondary template-version" :text="template.default_version || '未设置默认版本'" />
                </div>
              </td>
              <td><OverflowTooltip :text="templateRuntimeSummary(template.spec)" /></td>
              <TableActionCell>
                <button v-if="template.enabled && !template.is_default" class="btn btn-sm" type="button" @click="setDefaultTemplate(template)">设为默认</button>
                <button class="btn btn-sm" type="button" @click="openTemplateEditor(template)">编辑</button>
                <button class="btn btn-sm btn-danger" type="button" @click="deleteTemplate(template)">删除</button>
              </TableActionCell>
            </tr>
          </tbody>
        </DataTable>
      </div>
      <EmptyState v-else message="尚未配置上线模板" />
    </section>

    <details v-if="application && templateDependencies.length" class="detail-section config-dependencies" :open="templateDependencies.some(item => !item.ready)"><summary>运行依赖 · {{ templateDependencies.length }} 项<span v-if="templateDependencies.some(item => !item.ready)" class="badge badge-danger">存在缺失</span></summary><div class="section-heading"><p>模板引用的文件资源会在发布前再次验证。</p><button class="btn btn-sm" @click="openResourceManagement">管理资源</button></div><div class="dependency-list"><div v-for="dependency in templateDependencies" :key="dependency.id" class="dependency-row"><div><strong>{{ dependency.template }}</strong><small>{{ dependency.type }} · {{ dependency.name }} · {{ dependency.key }} → {{ dependency.path }}</small></div><span class="badge" :class="dependency.ready ? 'badge-online' : 'badge-danger'">{{ dependency.ready ? '可用' : '缺失' }}</span></div></div></details>
    </component>

    <component :is="panelComponent" v-show="activeTab === 'access' && application" v-bind="panelProps" class="detail-tab-card detail-access-card">

    <section v-if="application" class="detail-section">
      <div class="section-heading"><div><h2>对外域名</h2><p v-if="application?.ingress_namespace">入口和证书保留在 {{ application.ingress_namespace }}，流量转发至当前运行环境。</p><p v-else>域名可以作为 HTTP Ingress 入口，也可以只保存为其他协议的访问标识。变更时仅同步实际启用的 Ingress。</p></div><div class="detail-heading-actions"><span class="detail-count">{{ endpoints.length }} 个域名</span><button class="btn btn-sm" @click="openCertificateManagement">导入/申请域名</button><button class="btn btn-sm btn-primary" @click="openEndpointEditor()">绑定域名</button></div></div>
      <div v-if="endpoints.length" class="endpoint-list"><div v-for="endpoint in endpoints" :key="endpoint.id" class="endpoint-row"><div><a v-if="endpoint.ingress_enabled !== false" class="endpoint-url" href="#" @click.prevent="openApplicationEndpoint(endpoint)">{{ endpoint.domain }}</a><span v-else class="endpoint-url endpoint-metadata">{{ endpoint.domain }}</span><small>{{ endpoint.path || '/' }} · Service {{ endpoint.service_port }} · {{ endpoint.protocol || 'TCP' }} · {{ endpoint.tls_enabled ? 'HTTPS' : 'HTTP' }} · {{ endpoint.ingress_enabled === false ? '仅域名标识' : 'Ingress' }} · <span class="endpoint-mode">{{ endpointAccessLabel(endpoint) }}</span></small></div><div class="btn-group"><button v-if="isProtectedConsole(endpoint) && endpoint.ingress_enabled !== false" class="btn btn-sm" @click="openLocalDebugEditor(endpoint)">本地联调</button><button class="btn btn-sm" @click="openEndpointEditor(endpoint)"><Pencil :size="14" /> 编辑</button><button class="btn btn-sm btn-danger" @click="removeEndpoint(endpoint)">解绑</button></div></div></div>
      <div v-else class="empty-inline">当前应用仅限集群内访问</div>
    </section>

    </component>

    <component :is="panelComponent" v-show="activeTab === 'releases' && application" v-bind="panelProps" class="detail-tab-card detail-releases-card">
      <div class="detail-card-toolbar"><span>发布记录</span><span class="detail-count">共 {{ releasesTotal }} 条</span></div>
      <div v-if="releases.length" class="table-wrap detail-table-wrap"><DataTable class="detail-release-table data-table--nowrap"><thead><tr><th>版本</th><th>镜像</th><th>模板</th><th>状态</th><th>时间</th></tr></thead><tbody>
        <tr v-for="release in releases" :key="release.id" class="clickable" @click="openRelease(release)">
          <td class="cell-primary release-version"><OverflowTooltip :text="release.version || `Release #${release.sequence}`" /></td>
          <td class="release-image"><OverflowTooltip :text="release.image || '-'" /></td>
          <td class="release-template"><OverflowTooltip :text="templateName(release.template_id) || '-'" /></td>
          <td><span class="badge" :class="releaseBadge(release.status)">{{ release.status }}</span></td>
          <td>{{ formatTime(release.created_at) }}</td>
        </tr>
      </tbody></DataTable></div>
      <EmptyState v-else message="暂无发布记录" />
    <PaginationControls :page="releasesPage" :page-size="releasesPageSize" :total="releasesTotal" :loading="releasesLoading" @page-change="changeReleasesPage" @page-size-change="changeReleasesPageSize" />
    </component>

    <ApplicationNamespaceMoveDialog v-if="showNamespaceMove" :key="applicationID" :application-id="applicationID" @close="showNamespaceMove = false" @error="mutationError = $event" @adopted="finishNamespaceMove" />
    <BaseModal teleport :open="showProjectTransfer" title="迁移到其他项目" :show-close="!transferringProject" :close-on-overlay="!transferringProject" :close-on-escape="!transferringProject" @close="closeProjectTransfer">
      <EmptyState v-if="transferOptionsResource.loading.value" variant="loading" message="正在读取可迁移项目..." />
      <template v-else-if="transferOptions">
        <p>{{ application?.name }} · {{ transferOptions.current_project.name }}</p>
        <p class="form-hint">继续在 {{ application?.environment?.namespace || application?.environment?.name }} 运行。保留发布历史和自动发布回调，迁移无需重启。</p>
        <p v-if="activeRelease" class="form-hint">当前部署版本 {{ activeRelease.version || `#${activeRelease.sequence}` }}</p>
        <div v-if="transferOptions.targets.length" class="form-group">
          <label class="form-label">目标项目</label>
          <SelectMenu v-model="transferTargetID" aria-label="目标项目" :disabled="transferringProject">
            <option :value="0" disabled>选择目标项目</option>
            <option v-for="project in transferOptions.targets" :key="project.id" :value="project.id">{{ project.name }}</option>
          </SelectMenu>
        </div>
        <EmptyState v-else message="暂无其他可迁移的项目" />
      </template>
      <template #actions>
        <button class="btn" :disabled="transferringProject" @click="closeProjectTransfer">取消</button>
        <button class="btn btn-primary" :disabled="!transferTargetID || transferringProject" @click="submitProjectTransfer">{{ transferringProject ? '迁移中...' : '确认迁移' }}</button>
      </template>
    </BaseModal>

    <BaseModal :open="showApplicationSettings && !showWorkloadEditor" :teleport="embeddedInWorkspace" title="应用设置" dialog-class="application-settings-modal capability-section" :close-on-overlay="!savingCapabilities" :close-on-escape="!savingCapabilities" @close="closeApplicationSettings">
      <section class="application-setting-group">
        <h3>工作负载类型</h3>
        <p class="form-hint">Deployment 适用于无状态服务，StatefulSet 适用于持久服务。</p>
        <div class="settings-workload-row"><SelectMenu v-model="workloadKind" class="form-select" aria-label="工作负载类型" :disabled="savingCapabilities"><option value="deployment">Deployment</option><option value="statefulset">StatefulSet</option></SelectMenu><button class="btn btn-sm" aria-label="修改工作负载类型" :disabled="savingCapabilities || workloadKind === (application?.workload_kind || 'deployment')" @click="showWorkloadEditor = true">迁移</button></div>
      </section>
      <section class="application-setting-group">
      <div class="section-heading"><div><h3>能力标签</h3><p>用于让受权管理台发现应用，不影响部署资源。</p></div><button class="btn btn-sm" :disabled="savingCapabilities" @click="addCapability">添加标签</button></div>
      <div v-if="capabilityItems.length" class="capability-list"><div v-for="(item, index) in capabilityItems" :key="index" class="capability-row"><input v-model="item.value" class="form-input" aria-label="能力标签" maxlength="64" placeholder="例如 hysteria2" :disabled="savingCapabilities" /><button class="icon-button" type="button" title="移除能力标签" :disabled="savingCapabilities" @click="removeCapability(index)"><Trash2 :size="16" /></button></div></div>
      <EmptyState v-else class="settings-empty" message="尚未设置能力标签" />
      </section>
      <template #actions><button class="btn btn-sm" :disabled="savingCapabilities" @click="closeApplicationSettings">取消</button><button class="btn btn-sm btn-primary" :disabled="savingCapabilities" @click="saveCapabilities">{{ savingCapabilities ? '保存中...' : '保存能力标签' }}</button></template>
    </BaseModal>
    <BaseModal :open="showWorkloadEditor" :teleport="embeddedInWorkspace" title="确认迁移工作负载" size="small" dialog-class="workload-editor" :close-on-overlay="!saving" :close-on-escape="!saving" @close="closeWorkloadEditor">
      <p class="form-hint">Deployment 适用于无状态服务，StatefulSet 适用于持久服务。迁移会先停止当前 Pod，再创建新的控制器并复用 PVC，服务会短暂中断。</p>
      <p class="workload-migration-summary">{{ application?.workload_kind === 'statefulset' ? 'StatefulSet' : 'Deployment' }} → {{ workloadKind === 'statefulset' ? 'StatefulSet' : 'Deployment' }}</p>
      <template #actions><button class="btn btn-sm" :disabled="saving" @click="closeWorkloadEditor">取消</button><button class="btn btn-sm btn-primary" :disabled="saving || workloadKind === (application?.workload_kind || 'deployment')" @click="updateWorkloadKind">{{ saving ? '迁移中...' : '确认迁移' }}</button></template>
    </BaseModal>

    <BaseModal :open="Boolean(webhookDialog)" :title="webhookDialogTitle" dialog-class="deploy-webhook-modal" teleport :close-on-overlay="!webhookBusy" :close-on-escape="!webhookBusy && !mutationError" @close="closeWebhookSettings">
      <template v-if="webhookDialog === 'settings'">
        <div class="deploy-webhook-status">
          <span>回调状态</span>
          <span class="badge" :class="deployWebhookStatus?.enabled && deployWebhookStatus.configured ? 'badge-online' : 'badge-offline'">{{ webhookStatusLabel }}</span>
        </div>
        <p class="modal-copy">测试环境默认开启，其他环境可在这里手动开启。</p>
        <div v-if="deployWebhookStatus?.enabled" class="deploy-webhook-example">
          <label class="form-label" for="deploy-webhook-url">回调地址</label>
          <div class="deploy-webhook-endpoint">
            <input id="deploy-webhook-url" class="form-input" aria-label="自动发布回调地址" readonly :value="deployWebhookURL" />
            <button class="icon-button" type="button" title="复制回调地址" aria-label="复制回调地址" @click="copyWebhookValue(deployWebhookURL)"><Copy :size="15" /></button>
          </div>
          <pre aria-label="CI 请求示例"><code>POST {{ deployWebhookURL }}
X-Cylism-Timestamp: Unix 秒
X-Cylism-Nonce: 至少 16 位随机值
X-Cylism-Signature: HMAC-SHA256(应用密钥, timestamp + "." + nonce + "." + 原始请求体) 的十六进制值

{"version":"1.2.3"}

启用数据库迁移的模板：
{"version":"1.2.3","migration":{"target":"202611220001"}}</code></pre>
        </div>
      </template>
      <template v-else-if="webhookDialog === 'secret'">
        <template v-if="generatedWebhookSecret"><p class="modal-copy">密钥仅显示本次。</p><code class="deploy-webhook-secret">{{ generatedWebhookSecret }}</code></template>
        <template v-else>
          <p v-if="!deployWebhookStatus?.enabled" class="modal-copy">开启后，CI 可使用新密钥向当前环境发起自动发布。</p>
          <p v-if="deployWebhookStatus?.configured" class="modal-copy">生成后，原有回调密钥将立即失效。</p>
        </template>
      </template>
      <p v-else-if="webhookDialog === 'disable'" class="modal-copy">{{ deployWebhookStatus?.configured ? '关闭后，现有密钥将立即失效。' : '关闭后，可在此重新开启并生成密钥。' }}</p>
      <template #actions>
        <template v-if="webhookDialog === 'settings'">
          <button v-if="deployWebhookStatus?.unavailable" class="btn btn-sm" type="button" @click="loadDeployWebhookStatus">重试读取</button>
          <button v-else-if="deployWebhookStatus" class="btn btn-sm" type="button" @click="webhookDialog = 'secret'">{{ webhookSecretAction }}</button>
          <button v-if="deployWebhookStatus?.enabled" class="btn btn-sm btn-danger" type="button" @click="webhookDialog = 'disable'">关闭回调</button>
        </template>
        <template v-else-if="webhookDialog === 'secret'">
          <button v-if="generatedWebhookSecret" class="btn btn-sm" type="button" @click="copyWebhookValue(generatedWebhookSecret)">复制密钥</button>
          <button v-else class="btn btn-sm" type="button" :disabled="webhookBusy" @click="backToWebhookSettings">取消</button>
          <button class="btn btn-sm btn-primary" type="button" :disabled="webhookBusy" @click="generatedWebhookSecret ? backToWebhookSettings() : generateWebhookSecret()">{{ generatedWebhookSecret ? '完成' : webhookBusy ? '生成中...' : webhookSecretAction }}</button>
        </template>
        <template v-else-if="webhookDialog === 'disable'">
          <button class="btn btn-sm" type="button" :disabled="webhookBusy" @click="backToWebhookSettings">取消</button>
          <button class="btn btn-sm btn-danger" type="button" :disabled="webhookBusy" @click="disableWebhook">{{ webhookBusy ? '关闭中...' : '确认关闭' }}</button>
        </template>
      </template>
    </BaseModal>

    <Teleport to="body"><div v-if="showTemplateEditor" class="overlay" :inert="databaseProvisionTemplate || databaseProvisionTaskID || pendingDatabaseUnbind ? '' : null" @click.self="!saving && closeTemplateEditor()"><div class="modal editor-modal" role="dialog" aria-modal="true" aria-label="上线模板编辑器"><div class="editor-header"><div><h2 class="modal-title">{{ editingTemplate ? '编辑上线模板' : '新建上线模板' }}</h2><p>{{ templateEditorSummary }}</p></div><label class="check-row"><input v-model="templateForm.enabled" type="checkbox" /> 启用</label></div><div class="template-editor-layout"><nav class="editor-nav" aria-label="模板配置分区"><button v-for="section in templateEditorSections" :key="section.id" type="button" :class="{ active: activeTemplateSection === section.id }" :aria-pressed="activeTemplateSection === section.id" :aria-controls="`template-${section.id}`" @click="selectTemplateSection(section.id)"><span>{{ section.label }}</span><small>{{ section.summary }}</small></button></nav><form id="template-editor-form" ref="templateEditorFormElement" class="template-editor-form" @submit.prevent="saveTemplate" @invalid.capture="revealInvalidTemplateSection">
      <section id="template-basic" v-show="activeTemplateSection === 'basic'" class="editor-section">
        <div class="editor-section-heading"><h3>基础信息</h3></div>
        <div class="template-field-group">
          <h4>模板信息</h4>
          <div class="template-field-grid">
            <label class="form-group">
              <span class="form-label">模板名称</span>
              <input v-model.trim="templateForm.name" class="form-input" required placeholder="标准生产配置" />
            </label>
            <label class="form-group">
              <span class="form-label">说明 <small class="optional-label">可选</small></span>
              <input v-model.trim="templateForm.description" class="form-input" placeholder="2 副本、HTTP 就绪检查" />
            </label>
          </div>
        </div>
        <div class="template-field-group">
          <h4>镜像与版本</h4>
          <div class="form-group">
            <label class="form-label" for="template-registry">镜像仓库</label>
            <SelectMenu id="template-registry" v-model.number="templateForm.registry_id" class="form-select" aria-label="镜像仓库">
              <option :value="0">自定义完整镜像地址</option>
              <option v-for="registry in registries" :key="registry.id" :value="registry.id">{{ registry.name }} · {{ registry.endpoint }}</option>
            </SelectMenu>
          </div>
          <div class="template-field-grid image-fields">
            <label class="form-group">
              <span class="form-label">镜像路径</span>
              <input v-model.trim="templateForm.image" class="form-input" required :placeholder="templateForm.registry_id ? 'commerce/order-api' : 'registry.example.com/order-api'" />
            </label>
            <label class="form-group">
              <span class="form-label">默认版本号 <small class="optional-label">可选</small></span>
              <input v-model.trim="templateForm.default_version" class="form-input" pattern="[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}" placeholder="1.4.2" />
              <span class="form-hint">发布时未指定版本，使用此值。</span>
            </label>
          </div>
        </div>
      </section>
      <section id="template-deployment" v-show="activeTemplateSection === 'deployment'" class="editor-section">
        <div class="editor-section-heading"><h3>服务部署</h3></div>
        <div class="template-field-group">
          <h4>容器与调度</h4>
          <div class="template-field-grid">
            <label class="form-group">
              <span class="form-label">容器端口</span>
              <input v-model.number="templateForm.container_port" type="number" min="1" class="form-input" required />
            </label>
            <label class="form-group">
              <span class="form-label">副本数</span>
              <input v-model.number="templateForm.replicas" type="number" min="1" class="form-input" :disabled="templateForm.volumes.length > 0" required />
              <span v-if="templateForm.volumes.length" class="form-hint">ReadWriteOnce 存储卷仅支持单副本。</span>
            </label>
          </div>
          <div class="form-group">
            <label class="form-label" for="template-node">部署节点</label>
            <SelectMenu id="template-node" v-model="templateForm.node_name" class="form-select" aria-label="部署节点">
              <option value="">由 Kubernetes 调度</option>
              <option v-for="node in clusterNodes" :key="node.name" :value="node.name">{{ node.display_name }} · hostname={{ node.name }}</option>
            </SelectMenu>
            <p class="form-hint">本地数据卷需要与其绑定节点一致，首次挂载 local-path 卷时会确定数据所在节点。</p>
          </div>
        </div>
        <div class="template-field-group">
          <div class="template-group-heading">
            <div>
              <h4>启动方式</h4>
              <p class="form-hint">{{ startupSummary }}</p>
            </div>
            <button type="button" class="btn btn-sm" @click="showStartupEditor = true">编辑启动方式</button>
          </div>
        </div>
        <BaseModal :open="showStartupEditor" title="启动命令与参数" size="large" @close="showStartupEditor = false">
          <p class="form-hint startup-hint">逐项传给容器，每项对应一个命令或参数。留空使用镜像中的默认配置。</p>
          <div class="template-field-grid">
            <div>
              <div class="template-group-heading"><h4>启动命令</h4><button type="button" class="btn btn-sm" @click="addCommandItem">添加命令</button></div>
              <div v-if="templateForm.command_items.length" class="value-list">
                <div v-for="(item, index) in templateForm.command_items" :key="index" class="value-row">
                  <input v-model="item.value" class="form-input" :aria-label="'启动命令 ' + (index + 1)" placeholder="/usr/bin/chromium-browser" />
                  <button type="button" class="icon-button" title="移除启动命令" aria-label="移除启动命令" @click="removeCommandItem(index)"><Trash2 :size="16" /></button>
                </div>
              </div>
            </div>
            <div>
              <div class="template-group-heading"><h4>启动参数</h4><button type="button" class="btn btn-sm" @click="addArgumentItem">添加参数</button></div>
              <div v-if="templateForm.argument_items.length" class="value-list">
                <div v-for="(item, index) in templateForm.argument_items" :key="index" class="value-row">
                  <input v-model="item.value" class="form-input" :aria-label="'启动参数 ' + (index + 1)" placeholder="--remote-debugging-port=9222" />
                  <button type="button" class="icon-button" title="移除启动参数" aria-label="移除启动参数" @click="removeArgumentItem(index)"><Trash2 :size="16" /></button>
                </div>
              </div>
            </div>
          </div>
          <template #actions><button type="button" class="btn btn-primary" @click="showStartupEditor = false">完成</button></template>
        </BaseModal>
      </section>
      <section id="template-storage" v-show="activeTemplateSection === 'storage'" class="editor-section">
        <div class="editor-section-heading"><h3>配置与存储</h3></div>
        <TemplateConfigurationEditor
          :form="templateForm"
          :application-name="application?.name"
          :configmaps="configResources"
          :secrets="secretResources"
          :application-id="applicationID"
          :template-id="editingTemplate?.id || ''"
          :revision="editingTemplate?.revision || 0"
          :database-bindings="templateDatabaseBindings"
          :cluster-id="application?.environment?.cluster_id || ''"
          :namespace="application?.environment?.namespace || ''"
          @error="mutationError = $event"
        >
          <template #file-actions>
            <button type="button" class="btn btn-sm" @click="showTLSMount = true">挂载 TLS 证书</button>
          </template>
          <section class="storage-volume-section">
            <div class="storage-volume-heading">
              <h4>数据卷挂载 <small v-if="templateForm.volumes.length">{{ templateForm.volumes.length }} 项</small></h4>
              <button type="button" class="btn btn-sm" :disabled="!mountableClaims.length" @click="addVolume">添加挂载</button>
            </div>
            <div v-if="templateForm.volumes.length" class="volume-list">
              <div v-for="(volume, index) in templateForm.volumes" :key="index" class="volume-row">
                <SelectMenu v-model="volume.claim_name" class="form-select" aria-label="数据卷">
                  <option v-for="claim in mountableClaims" :key="claim.name" :value="claim.name">{{ claim.name }} · {{ claim.phase || 'Pending' }} · {{ claim.storage || '容量未知' }}{{ claim.bound_node ? ` · ${claim.bound_node}` : '' }}{{ claim.managed ? ' · 平台' : ' · 已有' }}</option>
                </SelectMenu>
                <input v-model.trim="volume.mount_path" class="form-input" required aria-label="数据卷挂载路径" placeholder="/data" />
                <label class="check-row"><input v-model="volume.read_only" type="checkbox" /> 只读</label>
                <button type="button" class="icon-button" title="移除数据卷挂载" aria-label="移除数据卷挂载" @click="removeVolume(index)"><Trash2 :size="16" /></button>
              </div>
            </div>
            <p v-else class="storage-volume-empty">{{ mountableClaims.length ? '尚未挂载数据卷' : '当前命名空间暂无可挂载的数据卷' }}</p>
          </section>
        </TemplateConfigurationEditor>
        <BaseModal :open="showTLSMount" title="挂载 TLS 证书" @close="showTLSMount = false">
          <div class="form-group">
            <label class="form-label">TLS 证书</label>
            <SelectMenu v-model="templateForm.tls_secret_name" class="form-select" aria-label="TLS 证书">
              <option value="">选择当前环境已就绪证书</option>
              <option v-for="certificate in readyTLSCertificates" :key="certificate.id" :value="certificate.tls_secret_name">{{ certificate.hostname }} · {{ certificate.tls_secret_name }}</option>
            </SelectMenu>
          </div>
          <div class="form-group">
            <label class="form-label" for="tls-mount-directory">挂载目录</label>
            <input id="tls-mount-directory" v-model.trim="templateForm.tls_mount_dir" class="form-input" placeholder="/etc/tls" />
          </div>
          <p class="form-hint">将 tls.crt 和 tls.key 添加到配置文件列表。</p>
          <template #actions>
            <button type="button" class="btn" @click="openCertificateManagement">申请证书</button>
            <button type="button" class="btn btn-primary" :disabled="!templateForm.tls_secret_name" @click="addTLSCertificateMounts">添加挂载</button>
          </template>
        </BaseModal>
      </section>
      <section id="template-resources" v-show="activeTemplateSection === 'resources'" class="editor-section">
        <div class="editor-section-heading"><h3>资源与健康</h3></div>
        <div class="template-field-group">
          <h4>资源配额</h4>
          <div class="template-field-grid">
            <QuantityInput label="CPU 请求" v-model:value="templateForm.resources.requests_cpu" v-model:unit="templateForm.resources.requests_cpu_unit" :units="['m', '']" />
            <QuantityInput label="CPU 限制" v-model:value="templateForm.resources.limits_cpu" v-model:unit="templateForm.resources.limits_cpu_unit" :units="['m', '']" />
            <QuantityInput label="内存请求" v-model:value="templateForm.resources.requests_memory" v-model:unit="templateForm.resources.requests_memory_unit" :units="['Mi', 'Gi']" />
            <QuantityInput label="内存限制" v-model:value="templateForm.resources.limits_memory" v-model:unit="templateForm.resources.limits_memory_unit" :units="['Mi', 'Gi']" />
          </div>
        </div>
        <div class="template-field-group">
          <h4>健康检查</h4>
          <p v-if="!hasTCPServicePort" class="form-hint">仅 UDP Service 不支持 HTTP/TCP 健康检查，请查看 Pod 和 Service Endpoint 状态。</p>
          <div v-else class="template-field-grid">
            <div v-for="probe in healthProbes" :key="probe.key" class="template-probe">
              <label class="check-row"><input v-model="templateForm.health[probe.key + '_enabled']" type="checkbox" /> {{ probe.label }}</label>
              <div v-if="templateForm.health[probe.key + '_enabled']" class="probe-fields">
                <SelectMenu v-model="templateForm.health[probe.key + '_type']" class="form-select" :aria-label="probe.label + '协议'">
                  <option value="http">HTTP</option>
                  <option value="tcp">TCP</option>
                </SelectMenu>
                <input v-if="templateForm.health[probe.key + '_type'] === 'http'" v-model="templateForm.health[probe.key + '_path']" class="form-input" :aria-label="probe.label + '路径'" placeholder="/healthz" />
              </div>
            </div>
          </div>
        </div>
      </section>
      <section id="template-migration" v-show="activeTemplateSection === 'migration'" class="editor-section">
        <div class="editor-section-heading"><h3>数据库连接与迁移</h3></div>
        <div v-for="group in templateDatabaseGroups" :key="group.role" class="template-field-group">
          <div class="template-group-heading">
            <h4>{{ group.label }}</h4>
            <button type="button" class="btn btn-sm" :disabled="saving" @click="saveTemplateAndOpenDatabaseBinding(group.role, group.role === 'primary' ? primaryDatabaseBinding : null)">{{ group.action }}</button>
          </div>
          <div v-if="group.bindings.length" class="template-database-facts">
            <div v-for="binding in group.bindings" :key="binding.id || binding.prefix" class="template-database-row">
              <div class="template-database-identity">
                <strong>{{ binding.name || binding.prefix }}</strong>
                <code v-if="binding.name && binding.name !== binding.prefix">{{ binding.prefix }}</code>
                <span>{{ binding.instance_name || `实例 ${binding.instance_id}` }} · {{ binding.database_name }} · {{ binding.username }}</span>
              </div>
              <div class="template-database-scope">
                <span v-if="group.role === 'additional'">{{ binding.access_mode === 'read_only' ? '只读' : binding.access_mode === 'read_write' ? '运行读写' : '沿用现有权限' }} · {{ binding.tables?.length ? binding.tables.join('、') : '整库' }}<template v-if="binding.allow_delete"> · 可删除</template></span>
                <span v-if="group.role === 'primary' && (binding.migration_username || templateForm.migration.enabled)">结构变更 · {{ binding.migration_username || '沿用原账号' }}</span>
                <span v-if="binding.checked_at" :title="binding.check_result">{{ formatTime(binding.checked_at) }} · {{ binding.check_result }}</span>
              </div>
              <div class="template-database-actions">
                <button type="button" class="icon-button" :disabled="databasePasswordLoading" :title="revealedDatabasePrefix === binding.prefix ? '隐藏数据库账号密码' : '查看数据库账号密码'" :aria-label="revealedDatabasePrefix === binding.prefix ? '隐藏数据库账号密码' : '查看数据库账号密码'" @click="toggleDatabasePassword(binding)">
                  <EyeOff v-if="revealedDatabasePrefix === binding.prefix" :size="14" /><Eye v-else :size="14" />
                </button>
                <button v-if="group.role === 'additional'" type="button" class="btn btn-sm" :disabled="saving || checkingDatabase" @click="saveTemplateAndOpenDatabaseBinding(group.role, binding)">编辑</button>
                <button type="button" class="btn btn-sm" :disabled="!binding.id || saving || checkingDatabase" @click="checkDatabaseBinding(binding)">检查</button>
                <button type="button" class="btn btn-sm" :disabled="!binding.id || saving || checkingDatabase" @click="pendingDatabaseUnbind = binding">解绑</button>
              </div>
              <div v-if="revealedDatabasePrefix === binding.prefix || templateDatabaseBindings.length === 1" class="template-database-password-value">
                <span v-if="revealedDatabasePrefix !== binding.prefix">••••••••</span>
                <code v-else>{{ revealedDatabasePassword }}</code>
                <button v-if="revealedDatabasePrefix === binding.prefix" type="button" class="icon-button" title="复制数据库账号密码" aria-label="复制数据库账号密码" @click="copyDatabasePassword"><Copy :size="14" /></button>
              </div>
            </div>
          </div>
          <p v-else class="form-hint">{{ group.empty }}</p>
          <MigrationConfigurationEditor v-if="group.role === 'primary' && migrationDatabasePrefix" :form="templateForm.migration" :database-prefix="migrationDatabasePrefix" />
        </div>
      </section>
      <section id="template-network" v-show="activeTemplateSection === 'network'" class="editor-section">
        <div class="editor-section-heading"><h3>服务网络</h3></div>
        <div class="template-field-group">
          <h4>访问方式</h4>
          <div class="template-field-grid">
            <div class="form-group">
              <label class="form-label" for="template-service-type">Service 类型</label>
              <SelectMenu id="template-service-type" v-model="templateForm.service.type" class="form-select" aria-label="Service 类型">
                <option value="ClusterIP">ClusterIP</option>
                <option value="NodePort">NodePort</option>
                <option value="LoadBalancer">LoadBalancer</option>
              </SelectMenu>
              <p class="form-hint">{{ serviceTypeHint }}</p>
            </div>
            <div v-if="templateForm.service.type !== 'ClusterIP'" class="form-group">
              <label class="form-label" for="template-traffic-policy">外部流量策略</label>
              <SelectMenu id="template-traffic-policy" v-model="templateForm.service.external_traffic_policy" class="form-select" aria-label="外部流量策略">
                <option value="">使用集群默认值</option>
                <option value="Cluster">Cluster</option>
                <option value="Local">Local</option>
              </SelectMenu>
            </div>
          </div>
        </div>
        <div class="template-field-group">
          <div class="template-group-heading"><h4>端口映射</h4><button type="button" class="btn btn-sm" @click="addServicePort">添加端口</button></div>
          <div class="service-port-list" :class="{ 'with-node-port': templateForm.service.type === 'NodePort' }">
            <div class="service-port-headings" aria-hidden="true">
              <span>名称</span><span>协议</span><span>Service 端口</span><span>Target Port</span><span v-if="templateForm.service.type === 'NodePort'">NodePort（可选）</span>
            </div>
            <div v-for="(servicePort, index) in templateForm.service.ports" :key="index" class="service-port-row">
              <input v-model.trim="servicePort.name" class="form-input" required aria-label="Service 端口名称" placeholder="端口名称" />
              <SelectMenu v-model="servicePort.protocol" class="form-select" aria-label="传输协议">
                <option value="TCP">TCP</option>
                <option value="UDP">UDP</option>
              </SelectMenu>
              <input v-model.number="servicePort.port" type="number" min="1" class="form-input" required aria-label="Service 端口" placeholder="Service 端口" />
              <input v-model.number="servicePort.target_port" type="number" min="1" class="form-input" required aria-label="Target Port" placeholder="Target Port" />
              <input v-if="templateForm.service.type === 'NodePort'" v-model.number="servicePort.node_port" type="number" min="1" class="form-input" aria-label="NodePort" placeholder="自动分配" />
              <button type="button" class="icon-button" title="移除 Service 端口" aria-label="移除 Service 端口" :disabled="templateForm.service.ports.length === 1" @click="removeServicePort(index)"><Trash2 :size="16" /></button>
            </div>
          </div>
          <p v-if="templateForm.service.type === 'NodePort'" class="form-hint">NodePort 留空由 Kubernetes 自动分配。</p>
          <p v-if="hasTCPServicePort" class="form-hint">HTTP 服务发布后，可在「对外域名」绑定已就绪域名。Ingress 只转发 HTTP/HTTPS，默认使用第一个 TCP Service 端口。</p>
          <p v-else class="form-hint">UDP 服务可通过 NodePort 或 LoadBalancer 对外提供访问。</p>
        </div>
        <div class="template-field-group">
          <h4>容器网络</h4>
          <div class="template-field-grid">
            <div class="form-group">
              <label class="form-label" for="template-dns">DNS 解析策略</label>
              <SelectMenu id="template-dns" v-model="templateForm.dns_ndots" class="form-select" aria-label="DNS 解析策略">
                <option value="">使用集群默认值</option>
                <option :value="1">优先查询完整域名（ndots=1，推荐）</option>
                <option v-if="templateForm.dns_ndots !== '' && templateForm.dns_ndots !== 1" :value="templateForm.dns_ndots">自定义（ndots={{ templateForm.dns_ndots }}）</option>
              </SelectMenu>
              <p class="form-hint">ndots=1 减少为完整 Service 域名尝试搜索后缀的请求。</p>
            </div>
            <div class="form-group">
              <span class="form-label">网络模式</span>
              <label class="check-row template-network-toggle"><input v-model="templateForm.host_network" type="checkbox" aria-label="使用宿主机网络" /> 使用宿主机网络</label>
            </div>
          </div>
        </div>
      </section>
    </form></div><div class="modal-actions editor-actions"><span class="editor-save-hint">保存后需发布或滚动重启以生效</span><button type="button" class="btn" :disabled="saving" @click="closeTemplateEditor">取消</button><button form="template-editor-form" class="btn btn-primary" :disabled="saving">{{ saving ? '保存中...' : '保存模板' }}</button></div></div></div></Teleport>
    <!-- These overlays share the template editor's z-index and must follow it in the teleport target. -->
    <ApplicationDatabaseProvisionDialog :open="Boolean(databaseProvisionTemplate) && !databaseProvisionTaskID" :application="application" :template="databaseProvisionTemplate" :binding="databaseProvisionBinding" :binding-role="databaseProvisionRole" :pendingTaskID="databaseProvisionTemplate && Number(databaseProvisionTemplate.id) === databaseProvisionPendingTemplateID ? databaseProvisionPendingTaskID : null" @close="closeDatabaseProvisionDialog" @created="databaseProvisionCreated" @view-task="openDatabaseProvisionTask" />
    <DatabaseTaskDialog :open="Boolean(databaseProvisionTaskID)" :taskID="databaseProvisionTaskID" :return-to-provision="Boolean(databaseProvisionTemplate)" :return-to-bindings="!databaseProvisionTemplate" :resources="[]" :clusters="[]" @close="closeDatabaseProvisionTask" />
    <BaseModal :open="Boolean(pendingDatabaseUnbind)" title="解绑数据库连接" size="small" teleport @close="!saving && (pendingDatabaseUnbind = null)">
      <p>解除 {{ pendingDatabaseUnbind?.name || pendingDatabaseUnbind?.prefix }} 的模板关联。数据库、账号及数据会保留，下次发布或滚动重启后移除连接变量。</p>
      <template #actions>
        <button type="button" class="btn" :disabled="saving" @click="pendingDatabaseUnbind = null">取消</button>
        <button type="button" class="btn btn-danger" :disabled="saving" @click="confirmDatabaseUnbind">确认解绑</button>
      </template>
    </BaseModal>
    <Teleport to="body"><div v-if="showEndpointEditor" class="overlay" @click.self="closeEndpointEditor"><div class="modal"><h2 class="modal-title">{{ editingEndpoint ? '编辑对外域名' : '绑定对外域名' }}</h2><form @submit.prevent="saveEndpoint">
      <div class="form-group"><label class="form-label">受管域名</label><SelectMenu v-model.number="endpointForm.domain_id" class="form-select" required><option :value="0" disabled>选择当前环境的域名</option><option v-for="domain in endpointDomains" :key="domain.id" :value="domain.id">{{ domain.hostname }}</option></SelectMenu><button type="button" class="btn btn-sm domain-management-link" @click="openCertificateManagement">导入/申请域名</button></div>
      <div class="form-row"><div class="form-group"><label class="form-label">Service 端口</label><SelectMenu v-model.number="endpointForm.service_port" class="form-select" required @change="syncEndpointProtocol"><option :value="0" disabled>选择端口</option><option v-for="port in endpointServicePorts" :key="`${port.port}-${port.protocol}`" :value="port.port">{{ port.port }} · {{ port.protocol }}{{ port.name ? ` · ${port.name}` : '' }}</option></SelectMenu></div><div class="form-group"><label class="form-label">协议</label><SelectMenu v-model="endpointForm.protocol" class="form-select" required><option value="TCP">TCP</option><option value="UDP">UDP</option></SelectMenu><p class="form-hint">必须与模板 Service 端口协议一致。</p></div></div>
      <div class="form-group"><label class="form-label">访问路径</label><input v-model.trim="endpointForm.path" class="form-input" required placeholder="/" /></div>
      <div class="form-group"><label class="form-label">访问入口</label><SelectMenu :model-value="endpointForm.ingress_enabled ? 'ingress' : 'record'" class="form-select" aria-label="访问入口" @update:model-value="endpointForm.ingress_enabled = $event === 'ingress'"><option value="record">仅记录域名</option><option v-if="endpointForm.protocol !== 'UDP'" value="ingress">启用 HTTP Ingress</option></SelectMenu><p class="form-hint">仅记录域名不会创建访问入口；HTTP Ingress 仅适用于 HTTP/HTTPS 服务。</p></div>
      <div v-if="endpointForm.ingress_enabled" class="form-group"><label class="form-label">入口用途</label><SelectMenu v-model="endpointForm.access_mode" class="form-select"><option value="public">普通访问</option><option value="protected_console">受保护控制台</option></SelectMenu><p class="form-hint">普通访问直接打开域名；受保护控制台打开前会由平台签发短期一次性会话。</p></div>
      <label class="check-row"><input v-model="endpointForm.tls_enabled" type="checkbox" /> {{ endpointForm.ingress_enabled ? '启用 HTTPS' : '标记为 HTTPS 域名' }}</label>
      <div class="modal-actions"><button type="button" class="btn" @click="closeEndpointEditor">取消</button><button class="btn btn-primary" :disabled="saving">{{ saving ? '保存中...' : '保存绑定' }}</button></div>
    </form></div></div></Teleport>
    <Teleport to="body"><div v-if="showLocalDebugEditor" class="overlay" @click.self="closeLocalDebugEditor"><div class="modal"><h2 class="modal-title">本地联调</h2><p class="form-hint">地址仅保存到当前浏览器。点击“本地打开”后，平台会签发一次性会话并跳转到此地址；本地前端可再代理 API 到云端服务。</p><form @submit.prevent="openLocalDebugEndpoint"><div class="form-group"><label class="form-label">本地访问地址</label><input v-model.trim="localDebugURL" class="form-input" required placeholder="http://localhost:5178" /><p class="form-hint">仅支持 http(s)://localhost、127.0.0.1 或 [::1]，可包含本地路径。</p></div><div class="modal-actions"><button type="button" class="btn" @click="closeLocalDebugEditor">取消</button><button class="btn btn-primary">本地打开</button></div></form></div></div></Teleport>
    <Teleport to="body"><div v-if="showRestartConfirmation" class="overlay" @click.self="closeRestartConfirmation"><div class="modal restart-modal"><h2 class="modal-title">重启应用</h2><p class="form-hint">将使用当前上线模板重建工作负载，并保留最近成功发布的镜像版本。模板中的配置变更将一并生效，服务可能短暂中断。</p><div class="modal-actions"><button type="button" class="btn" :disabled="restarting" @click="closeRestartConfirmation">取消</button><button type="button" class="btn btn-primary" :disabled="restarting" @click="restartApplication"><RefreshCw :size="14" :class="{ 'is-spinning': restarting }" />{{ restarting ? '重启中...' : '确认重启' }}</button></div></div></div></Teleport>
    <ErrorNoticeModal :open="Boolean(mutationError)" :message="mutationError" teleport @close="mutationError = ''" />
  </div>
</template>

<script setup>
import DataTable from '../../components/DataTable.vue'
import TableActionCell from '../../components/TableActionCell.vue'
import { databaseBindingKeys } from './databaseBindings.js'
import MigrationConfigurationEditor from './MigrationConfigurationEditor.vue'
import { migrationForm, migrationPayload } from './migration.js'
import { computed, defineComponent, h, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { deploymentReturnPath } from './deployment-navigation.js'
import { Copy, Eye, EyeOff, Pencil, RefreshCw, Settings, Trash2 } from 'lucide-vue-next'
import PageBackLink from '../../components/PageBackLink.vue'
import {
  createDeploymentTemplate,
  createEndpoint,
  createIntegrationHandoff,
  disableApplicationDeployWebhook,
  deleteDeploymentTemplate,
  deleteEndpoint,
  getApplication,
  getApplicationProjectTransferOptions,
  getApplicationDeployWebhook,
  getApplicationConfigResources,
  getApplicationEndpoints,
  getApplicationSecretResources,
  getDeploymentTemplates,
  getImageRegistries,
  inspectDeploymentTemplateSecret,
  generateApplicationDeployWebhookSecret,
  restartApplication as restartApplicationRequest,
  saveApplicationCapabilities,
  setDefaultDeploymentTemplate,
  transferApplicationProject,
  updateDeploymentTemplate,
  updateEndpoint,
  updateWorkloadKind as updateWorkloadKindRequest,
} from '../../api/applications.js'
import { getManagedDomains } from '../../api/domains.js'
import { createDatabaseOperation, getDatabaseExecutionNodes, getDatabaseOperation, unbindDatabase } from '../../api/databases.js'
import PaginationControls from '../../components/PaginationControls.vue'
import { usePaginatedResource } from '../../composables/usePaginatedResource.js'
import { getApplicationReleasePage } from '../../api/list-pages.js'
import { useAsyncResource } from '../../composables/useAsyncResource.js'
import { usePolling } from '../../composables/usePolling.js'
import { getClusterPersistentVolumeInventory } from '../../api/storage.js'
import { getClusterNodes, getClusterServers } from '../../api/cluster.js'
import SurfaceCard from '../../components/SurfaceCard.vue'
import SelectMenu from '../../components/SelectMenu.vue'
import BaseModal from '../../components/BaseModal.vue'
import OverflowTooltip from '../../components/OverflowTooltip.vue'
import EmptyState from '../../components/EmptyState.vue'
import SectionTabsHeader from '../../components/SectionTabsHeader.vue'
import ApplicationRuntime from './ApplicationRuntime.vue'
import ApplicationNamespaceMoveDialog from './ApplicationNamespaceMoveDialog.vue'
import ApplicationDatabaseProvisionDialog from './ApplicationDatabaseProvisionDialog.vue'
import DatabaseTaskDialog from '../cloud/DatabaseTaskDialog.vue'
import TemplateConfigurationEditor from './TemplateConfigurationEditor.vue'
import ErrorNoticeModal from '../../components/ErrorNoticeModal.vue'
import { formatDateTime as formatTime } from '../../utils/formatters.js'

const QuantityInput = defineComponent({
  props: { label: String, value: Number, unit: String, units: Array }, emits: ['update:value', 'update:unit'],
  setup(props, { emit }) {
    return () => h('div', { class: 'form-group' }, [
      h('label', { class: 'form-label' }, props.label),
      h('div', { class: 'unit-input' }, [
        h('input', { class: 'form-input', type: 'number', min: 1, 'aria-label': props.label, value: props.value, onInput: event => emit('update:value', Number(event.target.value)) }),
        h(SelectMenu, {
          ariaLabel: props.label + '单位',
          modelValue: props.unit,
          'onUpdate:modelValue': value => emit('update:unit', value),
        }, { default: () => props.units.map(unit => h('option', { value: unit }, unit || '核')) }),
      ]),
    ])
  },
})

const props = defineProps({ applicationID: { type: String, required: true }, workspaceTab: String, workspacePath: String })
const router = useRouter()
const detailTabs = [{ id: 'runtime', label: '运行概览' }, { id: 'releases', label: '发布记录' }, { id: 'config', label: '部署配置' }, { id: 'access', label: '访问入口' }]
const route = useRoute()
const embeddedInWorkspace = computed(() => Boolean(props.workspacePath))
const panelComponent = computed(() => embeddedInWorkspace.value ? 'div' : SurfaceCard)
const panelProps = computed(() => embeddedInWorkspace.value ? {} : { as: 'div', padding: 'none' })
const standaloneTab = ref(detailTabs.some(tab => tab.id === route?.query?.tab) ? route.query.tab : 'runtime')
const activeTab = computed(() => embeddedInWorkspace.value ? props.workspaceTab : standaloneTab.value)
watch(() => route?.query?.tab, tab => { if (detailTabs.some(item => item.id === tab)) standaloneTab.value = tab })
const application = ref(null)
defineExpose({ ready: computed(() => Boolean(application.value)), openApplicationSettings, openProjectTransfer, openNamespaceMove })
const activeRelease = ref(null)
const sourcePath = computed(() => deploymentReturnPath(route?.query?.return_to))
const backPath = computed(() => {
  if (sourcePath.value.startsWith('/projects/') || sourcePath.value.split(/[?#]/, 1)[0] === '/applications') return sourcePath.value
  const projectID = application.value?.management_project_id
  return projectID ? `/projects/${projectID}?tab=environments` : '/applications'
})
const transferOptionsResource = useAsyncResource(({ signal }, id) => getApplicationProjectTransferOptions(id, { signal }), null)
const transferOptions = transferOptionsResource.data
const showProjectTransfer = ref(false)
const showNamespaceMove = ref(false)
const transferTargetID = ref(0)
const transferringProject = ref(false)
const runtimeReleases = computed(() => activeRelease.value ? [activeRelease.value] : [])
const releaseHistoryResource = usePaginatedResource((query, options) => getApplicationReleasePage(query.applicationID, query, options), 'items')
const { items: releases, total: releasesTotal, page: releasesPage, pageSize: releasesPageSize, loading: releasesLoading, changePage: changeReleasesPage, changePageSize: changeReleasesPageSize } = releaseHistoryResource
watch(releaseHistoryResource.error, cause => { if (cause) readError.value = cause.message || '读取发布记录失败' })
const templates = ref([])
const endpoints = ref([])
const domains = ref([])
const runtimeDomains = ref([])
const registries = ref([])
const configResources = ref([])
const secretResources = ref([])
const persistentVolumeClaims = ref([])
const mountableClaims = computed(() => persistentVolumeClaims.value.filter(claim => !claim.read_only && (!claim.managed || !claim.environment_id || Number(claim.environment_id) === Number(application.value?.environment_id))))
const clusterNodes = ref([])
const storageResourcesLoaded = ref(false)
const storageResourcesLoading = ref(false)
const readError = ref('')
const mutationError = ref('')
const saving = ref(false)
const restarting = ref(false)
const deployWebhookStatus = ref(null)
const webhookSecretAction = computed(() => {
  const status = deployWebhookStatus.value
  if (!status?.enabled) return '开启并生成密钥'
  return status.configured ? '轮换密钥' : '生成密钥'
})
const webhookStatusLabel = computed(() => {
  const status = deployWebhookStatus.value
  if (!status) return '读取中'
  if (status.unavailable) return '读取失败'
  if (!status.enabled) return '已关闭'
  return status.configured ? '已启用' : '待配置密钥'
})
const webhookBusy = ref(false)
const webhookDialog = ref('')
const generatedWebhookSecret = ref('')
const webhookDialogTitle = computed(() => {
  if (webhookDialog.value === 'secret') return generatedWebhookSecret.value ? '自动发布密钥' : webhookSecretAction.value
  if (webhookDialog.value === 'disable') return '关闭自动发布回调'
  return '自动发布设置'
})
let deployWebhookStatusRequest = 0
const deployWebhookURL = computed(() => `${window.location.origin}/api/applications/${encodeURIComponent(props.applicationID)}/deployments`)
const showTemplateEditor = ref(false)
const showTLSMount = ref(false)
const showStartupEditor = ref(false)
const activeTemplateSection = ref('basic')
const templateEditorFormElement = ref(null)
const editingTemplate = ref(null)
const databaseProvisionTemplate = ref(null)
const databaseProvisionBinding = ref(null)
const databaseProvisionRole = ref('primary')
const pendingDatabaseUnbind = ref(null)
const checkingDatabase = ref(false)
const revealedDatabasePrefix = ref('')
const databaseProvisionTaskID = ref(null)
const databaseProvisionPendingTemplateID = ref(null)
const databaseProvisionPendingTaskID = ref(null)
const revealedDatabasePassword = ref(null)
const databasePasswordLoading = ref(false)
let databasePasswordRequest = 0
const showEndpointEditor = ref(false)
const editingEndpoint = ref(null)
const showLocalDebugEditor = ref(false)
const localDebugEndpoint = ref(null)
const showRestartConfirmation = ref(false)
const localDebugURL = ref('')
const workloadKind = ref('deployment')
const capabilityItems = ref([])
const savingCapabilities = ref(false)
const showApplicationSettings = ref(false)
const showWorkloadEditor = ref(false)
const templateForm = ref(newTemplateForm())
const endpointForm = ref(newEndpointForm())
const applicationResource = useAsyncResource(async ({ signal }) => {
  const result = await getApplication(props.applicationID, { signal, omitReleases: true })
  const namespace = result.application?.environment?.namespace || ''
  const clusterID = result.application?.environment?.cluster_id
  const environmentID = result.application?.environment_id
  const ingressEnvironmentID = result.application?.ingress_environment_id
  const [loadedTemplates, loadedEndpoints, loadedDomains, loadedRegistries, configmaps, secrets, loadedRuntimeDomains] = await Promise.all([
    getDeploymentTemplates(props.applicationID, { signal }),
    getApplicationEndpoints(props.applicationID, { signal }),
    getManagedDomains({ environmentID: ingressEnvironmentID || environmentID }, { signal }),
    getImageRegistries({ projectID: result.application?.project_id }, { signal }),
    clusterID ? getApplicationConfigResources(clusterID, namespace, { signal }) : Promise.resolve([]),
    clusterID ? getApplicationSecretResources(clusterID, namespace, { signal }) : Promise.resolve([]),
    ingressEnvironmentID ? getManagedDomains({ environmentID }, { signal }) : Promise.resolve(null),
  ])
  return { result, loadedTemplates, loadedEndpoints, loadedDomains, loadedRegistries, configmaps, secrets, loadedRuntimeDomains }
}, null)
const releaseHistoryPolling = usePolling(refreshReleaseHistory, { interval: 5000 })
const storageResource = useAsyncResource(({ signal }, clusterID, namespace) => Promise.all([
  getClusterPersistentVolumeInventory(clusterID, { namespace }, { signal }),
  getClusterNodes({ signal }, clusterID),
  getClusterServers({ signal }),
]), null)

const endpointDomains = computed(() => domains.value.filter(domain => domain.enabled && (!endpointForm.value.ingress_enabled || !endpointForm.value.tls_enabled || domain.certificate?.status === 'Ready')))
const endpointServicePorts = computed(() => {
  const template = templates.value.find(item => item.is_default) || templates.value.find(item => item.enabled) || templates.value[0]
  return template ? servicePortsFromSpec(template.spec?.service, template.spec?.container_port || 8080) : []
})
const readyTLSCertificates = computed(() => runtimeDomains.value.filter(domain => domain.enabled && domain.certificate?.status === 'Ready' && domain.tls_secret_name))
const templateDependencies = computed(() => templates.value.flatMap(template => (template.spec?.file_mounts || []).map((mount, index) => {
  if (mount.source_type === 'application_config' || mount.source_type === 'application_secret') {
    const isSecret = mount.source_type === 'application_secret'
    return { id: `${template.id}-${index}`, template: template.name, type: isSecret ? '应用 Secret' : '应用 ConfigMap', name: `${application.value?.name || '应用'}-${isSecret ? 'secret' : 'config'}`, key: mount.key, path: mount.mount_path, ready: Object.prototype.hasOwnProperty.call(isSecret ? (template.spec?.secrets || {}) : (template.spec?.config || {}), mount.key) }
  }
  const resource = fileMountResources(mount.source_type).find(item => item.name === mount.source_name)
  return { id: `${template.id}-${index}`, template: template.name, type: mount.source_type === 'secret' ? 'Secret' : 'ConfigMap', name: mount.source_name, key: mount.key, path: mount.mount_path, ready: !!resource && (resource.keys || []).includes(mount.key) }
})))
const templateDatabaseBindings = computed(() => editingTemplate.value?.database_bindings || (editingTemplate.value?.database_binding ? [{ ...editingTemplate.value.database_binding, instance_name: editingTemplate.value.database_instance_name }] : []))
const primaryDatabaseBinding = computed(() => {
  const bindings = templateDatabaseBindings.value
  return bindings.find(binding => binding.role === 'primary') || bindings.find(binding => !binding.role && bindings.length === 1) || null
})
const templateDatabaseGroups = computed(() => [
  { role: 'primary', label: '主数据库', bindings: primaryDatabaseBinding.value ? [primaryDatabaseBinding.value] : [], action: primaryDatabaseBinding.value ? '更换主数据库' : '绑定主数据库', empty: '尚未绑定主数据库' },
  { role: 'additional', label: '附加数据库', bindings: templateDatabaseBindings.value.filter(binding => binding !== primaryDatabaseBinding.value), action: '新增附加数据库', empty: '尚未绑定附加数据库' },
])
const migrationDatabasePrefix = computed(() => {
  const saved = editingTemplate.value?.spec?.migration
  return primaryDatabaseBinding.value?.prefix || (saved?.enabled ? saved.database_prefix : '')
})
const healthProbes = [
  { key: 'readiness', label: '就绪检查' },
  { key: 'liveness', label: '存活检查' },
]
const hasTCPServicePort = computed(() => templateForm.value.service.ports.some(port => port.protocol === 'TCP'))
const templateEditorSections = computed(() => {
  const form = templateForm.value
  const databaseKeys = new Set(templateDatabaseBindings.value.flatMap(databaseBindingKeys))
  const variableCount = [...form.config_items, ...form.secret_items].filter(item => !item.file_only && !databaseKeys.has(item.key)).length
  return [
    { id: 'basic', label: '基础信息', summary: form.name || '模板与镜像' },
    { id: 'deployment', label: '服务部署', summary: `${form.replicas} 副本 · ${form.node_name || '自动调度'}` },
    { id: 'storage', label: '配置与存储', summary: `${variableCount} 个变量 · ${form.file_mounts.length} 个文件 · ${form.volumes.length} 个卷` },
    { id: 'resources', label: '资源与健康', summary: `${form.resources.limits_cpu}${form.resources.limits_cpu_unit || ' 核'} · ${form.resources.limits_memory}${form.resources.limits_memory_unit}` },
    { id: 'migration', label: '数据库连接与迁移', summary: `${templateDatabaseBindings.value.length} 条连接${form.migration.enabled ? ' · 发布前迁移' : ''}` },
    { id: 'network', label: '服务网络', summary: `${form.service.type}${form.dns_ndots === '' ? '' : ` · ndots=${form.dns_ndots}`}` },
  ]
})
const startupSummary = computed(() => {
  const commands = stringValues(templateForm.value.command_items).length
  const args = stringValues(templateForm.value.argument_items).length
  return [commands && (commands + ' 项命令'), args && (args + ' 项参数')].filter(Boolean).join(' · ') || '使用镜像默认配置'
})
const templateEditorSummary = computed(() => `${templateForm.value.replicas} 副本 · ${templateServiceSummary(templateForm.value.service)}`)
const serviceTypeHint = computed(() => ({
  ClusterIP: '仅集群内访问；HTTP 服务可通过域名入口暴露。',
  NodePort: '通过节点 IP 和端口访问；需配置外部网络策略。',
  LoadBalancer: '由集群负载均衡器分配外部地址，适用于 TCP 或 UDP 直出。',
}[templateForm.value.service.type] || ''))

function newServicePort(index, targetPort) { return { name: `port-${index}`, port: 80, target_port: targetPort, protocol: 'TCP', node_port: null } }
function servicePortsFromSpec(service, containerPort) { const ports = service?.ports?.length ? service.ports : [{ name: 'service', port: service?.port || 80, target_port: service?.target_port || containerPort, protocol: service?.protocol || 'TCP', node_port: service?.node_port || null }]; return ports.map((port, index) => ({ name: port.name || `port-${index + 1}`, port: port.port, target_port: port.target_port, protocol: port.protocol || 'TCP', node_port: port.node_port || null })) }
function newTemplateForm() { return { name: '', description: '', enabled: true, default_version: '', migration: migrationForm(), registry_id: 0, image: '', command_items: [], argument_items: [], container_port: 8080, replicas: 1, node_name: '', host_network: false, dns_ndots: '', volumes: [], file_mounts: [], tls_secret_name: '', tls_mount_dir: '/etc/tls', config_items: [], secret_items: [], delete_secret_keys: [], resources: { requests_cpu: 100, requests_cpu_unit: 'm', requests_memory: 128, requests_memory_unit: 'Mi', limits_cpu: 500, limits_cpu_unit: 'm', limits_memory: 512, limits_memory_unit: 'Mi' }, health: { readiness_enabled: true, readiness_type: 'http', readiness_path: '/healthz', liveness_enabled: false, liveness_type: 'http', liveness_path: '/healthz' }, service: { type: 'ClusterIP', external_traffic_policy: '', ports: [newServicePort(1, 8080)] } } }
function newEndpointForm() { return { domain_id: 0, path: '/', service_port: 0, protocol: 'TCP', tls_enabled: false, ingress_enabled: false, access_mode: 'public' } }
function releaseBadge(status) { return status === 'succeeded' ? 'badge-online' : status === 'failed' ? 'badge-danger' : 'badge-offline' }
function templateName(id) { return templates.value.find(template => template.id === id)?.name }
function templateDatabaseBindingLabel(template) { const binding = template.database_binding; return binding ? `${template.database_instance_name || `实例 ${binding.instance_id}`} · ${binding.database_name || '未记录库名'} · ${binding.username || '未记录账号'}` : '' }
function clearDatabasePassword() { databasePasswordRequest++; revealedDatabasePassword.value = null; revealedDatabasePrefix.value = ''; databasePasswordLoading.value = false }
async function toggleDatabasePassword(binding) {
  if (revealedDatabasePrefix.value === binding.prefix) { clearDatabasePassword(); return }
  clearDatabasePassword()
  if (!binding || !props.applicationID || !editingTemplate.value?.id || databasePasswordLoading.value) return
  const request = ++databasePasswordRequest
  databasePasswordLoading.value = true
  try {
    const result = await inspectDeploymentTemplateSecret(props.applicationID, editingTemplate.value.id, {
      key: `${binding.prefix}_PASSWORD`, revision: editingTemplate.value.revision,
    }, { cache: 'no-store' })
    if (request !== databasePasswordRequest) return
    if (result?.revision !== editingTemplate.value.revision || typeof result.value !== 'string') throw new Error('模板已更新，请关闭后重新打开编辑器')
    revealedDatabasePassword.value = result.value
    revealedDatabasePrefix.value = binding.prefix
  } catch (error) {
    if (request === databasePasswordRequest) mutationError.value = error.message || '读取数据库账号密码失败'
  } finally {
    if (request === databasePasswordRequest) databasePasswordLoading.value = false
  }
}
async function copyDatabasePassword() {
  if (revealedDatabasePassword.value === null) return
  try {
    await navigator.clipboard.writeText(revealedDatabasePassword.value)
  } catch {
    mutationError.value = '复制失败，请手动复制已显示的密码'
  }
}
function quantityInput(value, unit) { const match = String(value || '').match(/^(\d+)(m|Mi|Gi)?$/); return { value: match ? Number(match[1]) : 1, unit: match?.[2] ?? unit } }
function formFromTemplate(template) { const spec = template.spec; const requestCPU = quantityInput(spec.resources?.requests_cpu, 'm'), requestMemory = quantityInput(spec.resources?.requests_memory, 'Mi'), limitCPU = quantityInput(spec.resources?.limits_cpu, 'm'), limitMemory = quantityInput(spec.resources?.limits_memory, 'Mi'); const disabledConfig = new Set(spec.config_disabled || []), disabledSecrets = new Set(spec.secrets_disabled || []), managedConfig = new Set(spec.config_managed_keys || []), managedSecrets = new Set(spec.secret_managed_keys || []); if (!spec.config_managed_keys?.length) (spec.file_mounts || []).filter(mount => mount.managed && mount.source_type === 'application_config').forEach(mount => managedConfig.add(mount.key)); if (!spec.secret_managed_keys?.length) (spec.file_mounts || []).filter(mount => mount.managed && mount.source_type === 'application_secret').forEach(mount => managedSecrets.add(mount.key)); return { ...newTemplateForm(), name: template.name, description: template.description || '', enabled: template.enabled, default_version: template.default_version || '', registry_id: spec.registry_id || 0, image: spec.image, migration: migrationForm(spec.migration), command_items: stringItems(spec.command), argument_items: stringItems(spec.args), container_port: spec.container_port, replicas: spec.replicas, node_name: spec.node_name || '', host_network: !!spec.host_network, dns_ndots: spec.dns_ndots ?? '', volumes: (spec.volumes || []).map(volume => ({ claim_name: volume.claim_name, mount_path: volume.mount_path, read_only: !!volume.read_only })), file_mounts: (spec.file_mounts || []).map(fileMount => ({ source_type: fileMount.source_type, source_name: fileMount.source_name, key: fileMount.key, mount_path: fileMount.mount_path })), config_items: keyValueItems(spec.config).map(item => ({ ...item, enabled: !disabledConfig.has(item.key), externally_managed: managedConfig.has(item.key), file_only: (spec.config_file_keys || []).includes(item.key) })), secret_items: Object.keys(spec.secrets || {}).map(key => ({ key, value: '', enabled: !disabledSecrets.has(key), externally_managed: managedSecrets.has(key), file_only: (spec.secret_file_keys || []).includes(key), original_key: key })), resources: { requests_cpu: requestCPU.value, requests_cpu_unit: requestCPU.unit, requests_memory: requestMemory.value, requests_memory_unit: requestMemory.unit, limits_cpu: limitCPU.value, limits_cpu_unit: limitCPU.unit, limits_memory: limitMemory.value, limits_memory_unit: limitMemory.unit }, health: { ...newTemplateForm().health, ...spec.health }, service: { type: spec.service?.type || 'ClusterIP', external_traffic_policy: spec.service?.external_traffic_policy || '', ports: servicePortsFromSpec(spec.service, spec.container_port) } } }
function stringItems(values) { return (values || []).map(value => ({ value })) }
function keyValueItems(values) { return Object.entries(values || {}).map(([key, value]) => ({ key, value, enabled: true, externally_managed: false })) }
function stringValues(items) { return items.map(item => item.value.trim()).filter(Boolean) }
function keyValueMap(items) { return items.reduce((result, item) => { if (item.key.trim()) result[item.key.trim()] = item.value; return result }, {}) }
function disabledKeys(items) { return items.filter(item => item.key.trim() && item.enabled === false).map(item => item.key.trim()) }
function fileMountResources(sourceType) { return sourceType === 'secret' ? secretResources.value : configResources.value }
function addTLSCertificateMounts() { showTLSMount.value = false; const directory = templateForm.value.tls_mount_dir.replace(/\/$/, '') || '/etc/tls'; const secretName = templateForm.value.tls_secret_name; const mounts = templateForm.value.file_mounts; for (const key of ['tls.crt', 'tls.key']) { const mountPath = `${directory}/${key}`; const existing = mounts.find(item => item.mount_path === mountPath); if (existing) { existing.source_type = 'secret'; existing.source_name = secretName; existing.key = key } else mounts.push({ source_type: 'secret', source_name: secretName, key, mount_path: mountPath }) } }
function fileOnlyKeys(items) { return items.filter(item => item.key.trim() && item.file_only).map(item => item.key.trim()) }
function validateConfiguration(form) {
  for (const file of form.file_mounts) {
    const missing = !file.key.trim() || !file.mount_path.trim() ||
      (['secret', 'configmap'].includes(file.source_type) && !file.source_name?.trim())
    if (missing) {
      selectTemplateSection('storage')
      throw new Error(`请补全配置文件「${file.key || '新配置文件'}」的名称、来源和挂载路径`)
    }
  }
  for (const items of [form.config_items, form.secret_items]) {
    const keys = new Set()
    for (const item of items) {
      const key = item.key.trim()
      if (!key) throw new Error('请填写配置名称，或移除未使用的配置项')
      if (keys.has(key)) throw new Error(`配置名称 ${key} 重复，请修改后保存`)
      if (item.file_edit && item.original_key !== key) throw new Error('逐项编辑期间不能修改文件名称，请先保存或撤销修改')
      if (item.original_key && item.original_key !== key && !item.value) throw new Error('修改已保存的敏感配置名称时，请重新填写内容')
      keys.add(key)
    }
  }
  for (const item of form.secret_items) {
    if (!item.original_key && !item.value.trim()) throw new Error(`请填写敏感配置 ${item.key} 的内容`)
  }
  for (const file of form.file_mounts) {
    const items = file.source_type === 'application_config' ? form.config_items : file.source_type === 'application_secret' ? form.secret_items : null
    if (items && !items.some(item => item.key === file.key && item.enabled !== false)) throw new Error(`配置文件 ${file.key || '未命名'} 必须引用已启用的配置内容`)
  }
}
function managedKeys(items) { return items.filter(item => item.key.trim() && item.externally_managed).map(item => item.key.trim()) }
function templatePayload() { const form = templateForm.value; validateConfiguration(form); const migration = migrationPayload(form.migration, migrationDatabasePrefix.value); const service = { type: form.service.type, external_traffic_policy: form.service.type === 'ClusterIP' ? '' : form.service.external_traffic_policy, ports: form.service.ports.map(port => ({ name: port.name, port: port.port, target_port: port.target_port, protocol: port.protocol, node_port: form.service.type === 'NodePort' ? port.node_port || 0 : 0 })) }; const fileMounts = form.file_mounts.map(({ source_type, source_name, key, mount_path }) => ({ source_type, source_name, key, mount_path })); return { ...(editingTemplate.value ? { revision: editingTemplate.value.revision, delete_secret_keys: form.delete_secret_keys } : {}), name: form.name, description: form.description, enabled: form.enabled, default_version: form.default_version, ...(form.secret_items.some(item => item.file_edit?.changes?.length) ? { secret_file_edits: form.secret_items.filter(item => item.file_edit?.changes?.length).map(item => item.file_edit) } : {}), spec: { image: form.image, ...(migration ? { migration } : {}), registry_id: form.registry_id, command: stringValues(form.command_items), args: stringValues(form.argument_items), container_port: form.container_port, replicas: form.replicas, node_name: form.node_name, host_network: form.host_network, ...(form.dns_ndots === '' ? {} : { dns_ndots: Number(form.dns_ndots) }), volumes: form.volumes, file_mounts: fileMounts, config: keyValueMap(form.config_items), config_disabled: disabledKeys(form.config_items), config_file_keys: fileOnlyKeys(form.config_items), config_managed_keys: managedKeys(form.config_items), secrets: keyValueMap(form.secret_items), secrets_disabled: disabledKeys(form.secret_items), secret_file_keys: fileOnlyKeys(form.secret_items), secret_managed_keys: managedKeys(form.secret_items), resources: { requests_cpu: `${form.resources.requests_cpu}${form.resources.requests_cpu_unit}`, requests_memory: `${form.resources.requests_memory}${form.resources.requests_memory_unit}`, limits_cpu: `${form.resources.limits_cpu}${form.resources.limits_cpu_unit}`, limits_memory: `${form.resources.limits_memory}${form.resources.limits_memory_unit}` }, health: hasTCPServicePort.value ? form.health : { ...form.health, readiness_enabled: false, liveness_enabled: false }, service } } }
function templateServiceSummary(service) { const ports = servicePortsFromSpec(service, 0); return `${service?.type || 'ClusterIP'} · ${ports.map(port => `${port.protocol} ${port.port}`).join(', ')}` }
function templateRuntimeSummary(spec) {
  const summary = `${spec.replicas} 副本 · ${spec.container_port} 容器端口 · ${templateServiceSummary(spec.service)}`
  return spec.dns_ndots == null ? summary : `${summary} · ndots=${spec.dns_ndots}`
}

let applicationLoadRequest = 0
function openNamespaceMove() { showNamespaceMove.value = true }
async function finishNamespaceMove(result) {
  showNamespaceMove.value = false
  await router.push({ path: '/applications', query: {
    project_id: result.project_id,
    environment_id: result.environment_id,
    ...(embeddedInWorkspace.value ? { application_id: props.applicationID, tab: activeTab.value } : {}),
  } })
}
async function openProjectTransfer() {
  transferTargetID.value = 0
  showProjectTransfer.value = true
  const result = await transferOptionsResource.refresh(props.applicationID)
  const error = transferOptionsResource.error.value
  if (showProjectTransfer.value && !result && error) {
    closeProjectTransfer()
    mutationError.value = error.message || '读取可迁移项目失败'
  }
}

function closeProjectTransfer() {
  if (transferringProject.value) return
  showProjectTransfer.value = false
  transferOptionsResource.cancel()
  transferOptions.value = null
}

async function submitProjectTransfer() {
  if (!transferOptions.value || !transferTargetID.value || transferringProject.value) return
  transferringProject.value = true
  const applicationID = props.applicationID
  try {
    const result = await transferApplicationProject(applicationID, transferOptions.value.current_project.id, transferTargetID.value)
    if (applicationID !== props.applicationID) return
    showProjectTransfer.value = false
    application.value = { ...application.value, management_project_id: result.project_id === application.value.project_id ? null : result.project_id }
    await router.push({ path: `/projects/${result.project_id}`, query: { tab: 'environments' } })
  } catch (error) {
    if (applicationID === props.applicationID) {
      showProjectTransfer.value = false
      mutationError.value = error.message || '迁移应用失败'
    }
  } finally {
    transferringProject.value = false
  }
}

async function loadApplication() {
  const request = ++applicationLoadRequest
  const applicationID = props.applicationID
  databaseProvisionTemplate.value = null
  databaseProvisionBinding.value = null
  pendingDatabaseUnbind.value = null
  databaseProvisionTaskID.value = null
  databaseProvisionPendingTemplateID.value = null
  databaseProvisionPendingTaskID.value = null
  closeProjectTransfer()
  if (releaseHistoryResource.filters.value.applicationID !== applicationID) releaseHistoryResource.reset()
  closeTemplateEditor()
  releaseHistoryPolling.stop()
  releaseHistoryResource.cancel()
  deployWebhookStatusRequest += 1
  deployWebhookStatus.value = null
  generatedWebhookSecret.value = ''
  webhookDialog.value = ''
  readError.value = ''
  storageResourcesLoaded.value = false
  persistentVolumeClaims.value = []
  clusterNodes.value = []
  const loaded = await applicationResource.refresh()
  if (request !== applicationLoadRequest) return false
  if (!loaded) {
    if (applicationResource.error.value) readError.value = applicationResource.error.value.message || '加载应用详情失败'
    return false
  }
  const { result, loadedTemplates, loadedEndpoints, loadedDomains, loadedRegistries, configmaps, secrets, loadedRuntimeDomains } = loaded
  application.value = result.application
  activeRelease.value = result.active_release || null
  capabilityItems.value = (result.application.capabilities || []).map(value => ({ value }))
  workloadKind.value = result.application.workload_kind || 'deployment'
  await releaseHistoryResource.load({ applicationID })
  if (request !== applicationLoadRequest) return
  templates.value = loadedTemplates || []
  endpoints.value = loadedEndpoints || []
  domains.value = loadedDomains || []
  runtimeDomains.value = loadedRuntimeDomains || domains.value
  registries.value = loadedRegistries || []
  configResources.value = configmaps || []
  secretResources.value = secrets || []
  syncReleaseHistoryPolling()
  return true
}
function openWebhookSettings() {
  webhookDialog.value = 'settings'
  void loadDeployWebhookStatus()
}
function closeWebhookSettings() {
  if (webhookBusy.value) return
  deployWebhookStatusRequest += 1
  generatedWebhookSecret.value = ''
  webhookDialog.value = ''
}
function backToWebhookSettings() {
  generatedWebhookSecret.value = ''
  webhookDialog.value = 'settings'
}
async function loadDeployWebhookStatus() {
  const applicationID = props.applicationID
  const request = ++deployWebhookStatusRequest
  deployWebhookStatus.value = null
  try {
    const status = await getApplicationDeployWebhook(applicationID)
    if (request !== deployWebhookStatusRequest || applicationID !== props.applicationID) return
    deployWebhookStatus.value = typeof status?.enabled === 'boolean' ? status : { unavailable: true }
  } catch (e) {
    if (request !== deployWebhookStatusRequest || applicationID !== props.applicationID) return
    deployWebhookStatus.value = { unavailable: true }
    mutationError.value = e.message || '读取自动发布配置失败'
  }
}
async function generateWebhookSecret() {
  const applicationID = props.applicationID
  deployWebhookStatusRequest += 1
  webhookBusy.value = true
  try {
    const { secret, ...status } = await generateApplicationDeployWebhookSecret(applicationID)
    if (applicationID !== props.applicationID) return
    generatedWebhookSecret.value = secret
    deployWebhookStatus.value = status
  } catch (e) {
    if (applicationID === props.applicationID) mutationError.value = e.message || '生成自动发布密钥失败'
  } finally { webhookBusy.value = false }
}
async function disableWebhook() {
  const applicationID = props.applicationID
  deployWebhookStatusRequest += 1
  webhookBusy.value = true
  try {
    const status = await disableApplicationDeployWebhook(applicationID)
    if (applicationID !== props.applicationID) return
    deployWebhookStatus.value = status
    backToWebhookSettings()
  } catch (e) {
    if (applicationID === props.applicationID) mutationError.value = e.message || '关闭自动发布失败'
  } finally { webhookBusy.value = false }
}
async function copyWebhookValue(value) { try { await navigator.clipboard.writeText(value) } catch { mutationError.value = '复制失败，请手动复制' } }
async function refreshReleaseHistory() { if (!releasesLoading.value) await releaseHistoryResource.refresh() }
function databaseProvisionCreated(taskID) {
  databaseProvisionPendingTemplateID.value = Number(databaseProvisionTemplate.value?.id) || null
  databaseProvisionPendingTaskID.value = Number(taskID) || null
  databaseProvisionTaskID.value = databaseProvisionPendingTaskID.value
}
function closeDatabaseProvisionDialog() {
  databaseProvisionTemplate.value = null
  if (!databaseProvisionPendingTaskID.value) databaseProvisionBinding.value = null
}
function openDatabaseProvisionTask(taskID) { databaseProvisionTaskID.value = Number(taskID) || null }

async function refreshDatabaseTemplate(templateID, { refreshForm = false } = {}) {
  const applicationID = props.applicationID
  const refreshed = await getDeploymentTemplates(applicationID)
  if (applicationID !== props.applicationID) return null
  templates.value = refreshed || []
  const template = templates.value.find(item => Number(item.id) === Number(templateID))
  if (template && Number(editingTemplate.value?.id) === Number(template.id)) {
    editingTemplate.value = template
    if (refreshForm) {
      clearDatabasePassword()
      templateForm.value = formFromTemplate(template)
    }
  }
  return template
}

async function closeDatabaseProvisionTask() {
  const taskID = databaseProvisionTaskID.value
  const templateID = databaseProvisionPendingTemplateID.value || editingTemplate.value?.id
  const isProvision = Boolean(databaseProvisionTemplate.value)
  databaseProvisionTaskID.value = null
  if (!taskID || !templateID) return
  try {
    const operation = await getDatabaseOperation(taskID)
    const status = operation?.task?.status
    if (status === 'succeeded' || status === 'cancelled' || (!isProvision && status === 'failed')) {
      databaseProvisionPendingTemplateID.value = null
      databaseProvisionPendingTaskID.value = null
      const template = await refreshDatabaseTemplate(templateID, { refreshForm: isProvision && status === 'succeeded' })
      if (isProvision && template) {
        if (status === 'succeeded') closeDatabaseProvisionDialog()
        else databaseProvisionTemplate.value = template
      }
    }
  } catch (error) {
    mutationError.value = error.message || '读取数据库任务失败'
  }
}

async function checkDatabaseBinding(binding) {
  if (checkingDatabase.value || !editingTemplate.value?.id) return
  checkingDatabase.value = true
  const applicationID = props.applicationID
  const templateID = editingTemplate.value.id
  try {
    const nodes = await getDatabaseExecutionNodes(application.value.environment.cluster_id)
    const name = (nodes || []).filter(node => node.database_allowed).sort((left, right) => left.name.localeCompare(right.name))[0]?.name
    if (!name) throw new Error('当前环境集群没有可运行数据库任务的节点')
    const task = await createDatabaseOperation({
      kind: 'provision', check_only: true, binding_id: binding.id, template_id: templateID,
      application_id: applicationID, environment_id: application.value.environment_id, database_instance_id: binding.instance_id, node_name: name,
    })
    if (applicationID === props.applicationID) openDatabaseProvisionTask(task.id)
  } catch (error) {
    mutationError.value = error.message || '检查数据库连接失败'
  } finally { checkingDatabase.value = false }
}

async function confirmDatabaseUnbind() {
  const binding = pendingDatabaseUnbind.value
  if (!binding || saving.value || !editingTemplate.value) return
  saving.value = true
  const templateID = editingTemplate.value.id
  try {
    await unbindDatabase(binding.instance_id, binding.id)
    const template = await refreshDatabaseTemplate(templateID)
    if (template) {
      const keys = new Set(databaseBindingKeys(binding))
      templateForm.value.config_items = templateForm.value.config_items.filter(item => !keys.has(item.key))
      templateForm.value.secret_items = templateForm.value.secret_items.filter(item => !keys.has(item.key))
      clearDatabasePassword()
    }
    pendingDatabaseUnbind.value = null
  } catch (error) {
    mutationError.value = error.message || '解绑数据库连接失败'
  } finally { saving.value = false }
}

async function saveTemplateAndOpenDatabaseBinding(role, binding = null) {
  if (saving.value) return
  if (editingTemplate.value?.id && Number(editingTemplate.value.id) === databaseProvisionPendingTemplateID.value) {
    databaseProvisionTemplate.value = editingTemplate.value
    return
  }
  if (templateEditorFormElement.value && !templateEditorFormElement.value.checkValidity()) {
    templateEditorFormElement.value.reportValidity()
    return
  }
  saving.value = true
  mutationError.value = ''
  try {
    const payload = templatePayload()
    const saved = editingTemplate.value
      ? await updateDeploymentTemplate(props.applicationID, editingTemplate.value.id, payload)
      : await createDeploymentTemplate(props.applicationID, payload)
    const templateID = Number(saved?.id || editingTemplate.value?.id)
    const refreshedTemplates = await getDeploymentTemplates(props.applicationID)
    templates.value = refreshedTemplates || []
    const template = templates.value.find(item => Number(item.id) === templateID)
    if (!template) throw new Error('模板已保存，但未能重新读取。请从模板列表重新打开数据库绑定。')
    editingTemplate.value = template
    templateForm.value = formFromTemplate(template)
    activeTemplateSection.value = 'migration'
    databaseProvisionBinding.value = binding
    databaseProvisionRole.value = role
    databaseProvisionTemplate.value = template
  } catch (error) {
    mutationError.value = error.message || '保存模板或打开数据库绑定失败'
  } finally {
    saving.value = false
  }
}
function syncReleaseHistoryPolling(immediate = false) {
  if (activeTab.value === 'releases' && application.value && !document.hidden) {
    releaseHistoryPolling.start({ immediate })
  } else {
    releaseHistoryPolling.stop()
    releaseHistoryResource.cancel()
  }
}
async function loadStorageResources() {
  if (storageResourcesLoaded.value || storageResourcesLoading.value || !application.value) return
  storageResourcesLoading.value = true
  try {
    const clusterID = application.value.environment?.cluster_id
    if (!clusterID) return
    const result = await storageResource.refresh(clusterID, application.value.environment?.namespace)
    if (!result) return
    const [items, clusterNodesResult, servers] = result
    persistentVolumeClaims.value = items || []
    const serverNames = new Map((servers || []).filter(server => Number(server.cluster_id) === Number(clusterID) && server.k8s_node_name).map(server => [server.k8s_node_name, server.name]))
    clusterNodes.value = (clusterNodesResult || []).map(node => ({ name: node.name, display_name: serverNames.get(node.name) || node.name }))
    storageResourcesLoaded.value = true
  } finally { storageResourcesLoading.value = false }
}
async function openRelease(release) {
  const query = new URLSearchParams({ tab: activeTab.value })
  if (sourcePath.value) query.set('return_to', sourcePath.value)
  await router.push({ path: `/applications/${props.applicationID}/releases/${release.id}`, query: { return_to: props.workspacePath || `/applications/${props.applicationID}?${query}` } })
}
function openTemplateEditor(template = null) { clearDatabasePassword(); editingTemplate.value = template; templateForm.value = template ? formFromTemplate(template) : newTemplateForm(); activeTemplateSection.value = 'basic'; showTemplateEditor.value = true; loadStorageResources() }
function selectTemplateSection(section) {
  activeTemplateSection.value = section
  nextTick(() => { if (templateEditorFormElement.value) templateEditorFormElement.value.scrollTop = 0 })
}
let invalidTemplateField = null
let reportingTemplateValidity = false
function revealInvalidTemplateSection(event) {
  if (reportingTemplateValidity) return
  event.preventDefault()
  if (invalidTemplateField) return
  const field = event.target
  const section = field.closest('.editor-section')
  if (!section) return
  invalidTemplateField = field
  selectTemplateSection(section.id.replace('template-', ''))
  nextTick(() => {
    try {
      for (let parent = field.parentElement; parent && parent !== templateEditorFormElement.value; parent = parent.parentElement) {
        if (parent.tagName === 'DETAILS') parent.open = true
      }
      // SelectMenu uses a hidden native select for validation; focus its trigger.
      const focusTarget = field.classList.contains('select-menu-native') ? field.parentElement.querySelector('button') : field
      focusTarget?.focus()
      if (focusTarget === field) {
        reportingTemplateValidity = true
        field.reportValidity()
      } else { mutationError.value = field.validationMessage || '请检查当前分区中的必填选项' }
    } finally { invalidTemplateField = null; reportingTemplateValidity = false }
  })
}
function closeTemplateEditor() { showStartupEditor.value = false; showTLSMount.value = false; clearDatabasePassword(); showTemplateEditor.value = false; editingTemplate.value = null; templateForm.value = newTemplateForm() }
function addCommandItem() { templateForm.value.command_items.push({ value: '' }) }
function removeCommandItem(index) { templateForm.value.command_items.splice(index, 1) }
function addArgumentItem() { templateForm.value.argument_items.push({ value: '' }) }
function removeArgumentItem(index) { templateForm.value.argument_items.splice(index, 1) }
function openApplicationSettings() { workloadKind.value = application.value.workload_kind || 'deployment'; capabilityItems.value = (application.value.capabilities || []).map(value => ({ value })); showApplicationSettings.value = true }
function closeApplicationSettings() { if (!savingCapabilities.value) showApplicationSettings.value = false }
function closeWorkloadEditor() { if (!saving.value) showWorkloadEditor.value = false }
function addCapability() { capabilityItems.value.push({ value: '' }) }
function removeCapability(index) { capabilityItems.value.splice(index, 1) }
async function saveCapabilities() { savingCapabilities.value = true; mutationError.value = ''; try { const capabilities = capabilityItems.value.map(item => item.value.trim()).filter(Boolean); const updated = await saveApplicationCapabilities(props.applicationID, capabilities); application.value = updated; capabilityItems.value = (updated.capabilities || []).map(value => ({ value })); showApplicationSettings.value = false } catch (e) { mutationError.value = e.message || '保存能力标签失败' } finally { savingCapabilities.value = false } }
function isProtectedConsole(endpoint) { return endpoint.access_mode === 'protected_console' }
function endpointAccessLabel(endpoint) { return isProtectedConsole(endpoint) ? '受保护控制台' : '普通访问' }
function endpointURL(endpoint) { return `${endpoint.tls_enabled ? 'https' : 'http'}://${endpoint.domain}${endpoint.path || '/'}` }
function localDebugStorageKey(endpoint) { return `cylism.protected-console.local-url:${endpoint.id}` }
async function openApplicationEndpoint(endpoint) { mutationError.value = ''; try { if (!isProtectedConsole(endpoint)) { window.open(endpointURL(endpoint), '_blank', 'noopener,noreferrer'); return } await openProtectedConsole(endpoint) } catch (e) { mutationError.value = e.message || '打开应用入口失败' } }
async function openProtectedConsole(endpoint, redirectURL = '') { const body = { endpoint_id: endpoint.id }; if (redirectURL) body.redirect_url = redirectURL; const result = await createIntegrationHandoff(props.applicationID, body); if (!result.handoff_url) throw new Error('应用入口跳转创建失败'); window.open(result.handoff_url, '_blank', 'noopener,noreferrer') }
function openLocalDebugEditor(endpoint) { localDebugEndpoint.value = endpoint; localDebugURL.value = window.localStorage.getItem(localDebugStorageKey(endpoint)) || 'http://localhost:5178'; showLocalDebugEditor.value = true }
function closeLocalDebugEditor() { showLocalDebugEditor.value = false; localDebugEndpoint.value = null; localDebugURL.value = '' }
async function openLocalDebugEndpoint() { mutationError.value = ''; try { const endpoint = localDebugEndpoint.value; if (!endpoint) return; window.localStorage.setItem(localDebugStorageKey(endpoint), localDebugURL.value); await openProtectedConsole(endpoint, localDebugURL.value); closeLocalDebugEditor() } catch (e) { mutationError.value = e.message || '打开本地联调失败' } }
function addVolume() { const claim = mountableClaims.value[0]; if (claim) templateForm.value.volumes.push({ claim_name: claim.name, mount_path: '/data', read_only: false }) }
function removeVolume(index) { templateForm.value.volumes.splice(index, 1) }
async function openResourceManagement() {
  await router.push({ path: `/cluster/${application.value.environment.cluster_id}/resources`, query: {
    tab: 'configs',
    ...(props.workspacePath ? { return_to: props.workspacePath } : {}),
  } })
}
async function openCertificateManagement() {
  if (!application.value) return
  await router.push({ path: '/applications/domains', query: {
    project_id: application.value.project_id,
    environment_id: activeTab.value === 'access' ? application.value.ingress_environment_id || application.value.environment_id : application.value.environment_id,
    application_id: props.applicationID,
    return_tab: activeTab.value,
    ...(props.workspacePath || sourcePath.value ? { return_to: props.workspacePath || sourcePath.value } : {}),
  } })
}
function addServicePort() { const ports = templateForm.value.service.ports; ports.push(newServicePort(ports.length + 1, templateForm.value.container_port)) }
function removeServicePort(index) { if (templateForm.value.service.ports.length > 1) templateForm.value.service.ports.splice(index, 1) }
async function saveTemplate() { saving.value = true; mutationError.value = ''; try { const payload = templatePayload(); if (editingTemplate.value) await updateDeploymentTemplate(props.applicationID, editingTemplate.value.id, payload); else await createDeploymentTemplate(props.applicationID, payload); closeTemplateEditor(); await loadApplication() } catch (e) { mutationError.value = e.message || '保存上线模板失败' } finally { saving.value = false } }
function openRestartConfirmation() { showRestartConfirmation.value = true }
function closeRestartConfirmation() { if (!restarting.value) showRestartConfirmation.value = false }
async function restartApplication() { restarting.value = true; mutationError.value = ''; try { const release = await restartApplicationRequest(props.applicationID); await releaseHistoryResource.load({ applicationID: props.applicationID }); showRestartConfirmation.value = false } catch (e) { mutationError.value = e.message || '重启应用失败' } finally { restarting.value = false } }
async function setDefaultTemplate(template) { mutationError.value = ''; try { await setDefaultDeploymentTemplate(props.applicationID, template.id); await loadApplication() } catch (e) { mutationError.value = e.message || '设置默认模板失败' } }
async function deleteTemplate(template) { mutationError.value = ''; try { await deleteDeploymentTemplate(props.applicationID, template.id); await loadApplication() } catch (e) { mutationError.value = e.message || '删除上线模板失败' } }
function openEndpointEditor(endpoint = null) { editingEndpoint.value = endpoint; if (endpoint) { const selected = endpointServicePorts.value.find(port => port.port === endpoint.service_port); endpointForm.value = { domain_id: endpoint.domain_id, path: endpoint.path || '/', service_port: endpoint.service_port || selected?.port || 0, protocol: endpoint.protocol || selected?.protocol || 'TCP', tls_enabled: endpoint.tls_enabled, ingress_enabled: endpoint.ingress_enabled !== false && (endpoint.protocol || selected?.protocol || 'TCP') !== 'UDP', access_mode: endpoint.access_mode || 'public' } } else { const form = newEndpointForm(); const first = endpointServicePorts.value[0]; if (first) { form.service_port = first.port; form.protocol = first.protocol } endpointForm.value = form } showEndpointEditor.value = true }
function syncEndpointProtocol() { const selected = endpointServicePorts.value.find(port => port.port === endpointForm.value.service_port); if (!selected) return; endpointForm.value.protocol = selected.protocol; if (selected.protocol === 'UDP') endpointForm.value.ingress_enabled = false }
function closeEndpointEditor() { showEndpointEditor.value = false; editingEndpoint.value = null; endpointForm.value = newEndpointForm() }
async function saveEndpoint() { saving.value = true; mutationError.value = ''; try { const current = editingEndpoint.value; const payload = { ...endpointForm.value }; if (!payload.service_port) { delete payload.service_port; delete payload.protocol } const saved = current ? await updateEndpoint(props.applicationID, current.id, payload) : await createEndpoint(props.applicationID, payload); if (current) endpoints.value = endpoints.value.map(endpoint => endpoint.id === saved.id ? saved : endpoint); else endpoints.value = [...endpoints.value, saved]; closeEndpointEditor() } catch (e) { mutationError.value = e.message || '保存域名绑定失败' } finally { saving.value = false } }
async function removeEndpoint(endpoint) { mutationError.value = ''; try { await deleteEndpoint(props.applicationID, endpoint.id); endpoints.value = endpoints.value.filter(item => item.id !== endpoint.id) } catch (e) { mutationError.value = e.message || '解绑域名失败' } }
async function updateWorkloadKind() { saving.value = true; mutationError.value = ''; try { application.value = await updateWorkloadKindRequest(props.applicationID, workloadKind.value); showWorkloadEditor.value = false } catch (e) { mutationError.value = e.message || '迁移工作负载失败'; } finally { saving.value = false } }
watch(() => props.applicationID, loadApplication, { immediate: true })
watch(activeTab, () => syncReleaseHistoryPolling(true))
onMounted(() => document.addEventListener('visibilitychange', onVisibilityChange))
onBeforeUnmount(() => document.removeEventListener('visibilitychange', onVisibilityChange))
function onVisibilityChange() { syncReleaseHistoryPolling(true) }
watch(() => endpointForm.value.protocol, protocol => { if (protocol === 'UDP') endpointForm.value.ingress_enabled = false })
watch(hasTCPServicePort, hasTCP => { if (!hasTCP) { templateForm.value.health.readiness_enabled = false; templateForm.value.health.liveness_enabled = false } })
watch(() => templateForm.value.volumes.length, count => { if (count) templateForm.value.replicas = 1 })
watch(() => templateForm.value.volumes.map(volume => volume.claim_name).join(','), () => { const bound = templateForm.value.volumes.map(volume => persistentVolumeClaims.value.find(claim => claim.name === volume.claim_name)).find(claim => claim?.bound_node); if (bound?.bound_node) templateForm.value.node_name = bound.bound_node })
</script>

<style scoped>
.page-header,.section-heading{display:flex;align-items:flex-start;justify-content:space-between;gap:var(--space-16)}.page-header{min-height:42px;align-items:center;margin-bottom:0}.page-header .page-title{min-width:0;overflow-wrap:anywhere}.page-subtitle,.section-heading p,.cell-primary small,.endpoint-row small,.dependency-row small,.empty-inline{margin:4px 0 0;color:var(--text-secondary);font-size:13px}.page-subtitle{margin-bottom:var(--space-24)}.detail-section{padding:var(--space-20) 0;border-top:1px solid var(--border-muted)}.section-heading{margin-bottom:var(--space-12)}.section-heading h2{margin:0;font-size:16px}.section-heading p{font-size:12px}.cell-primary small,.endpoint-row small,.dependency-row small{display:block;font-size:11px}.endpoint-list,.dependency-list{display:grid;gap:8px}.endpoint-row,.dependency-row{display:flex;align-items:center;justify-content:space-between;gap:var(--space-12);padding:12px;border:1px solid var(--border-muted);border-radius:var(--radius-control);background:var(--surface-subtle)}.endpoint-url{color:var(--action-primary);font-weight:700;text-decoration:none}.endpoint-url:hover{color:var(--action-primary-hover)}.workload-kind-row{display:flex;align-items:center;gap:8px}.workload-kind-row .form-select{width:180px}.empty-inline{padding:12px 0}.editor-modal{width:min(900px,calc(100vw - 32px))}.check-row{display:flex;align-items:center;gap:8px;margin:var(--space-12) 0;color:var(--text-secondary);font-size:13px}.unit-input{display:grid;grid-template-columns:minmax(0,1fr) 76px;gap:6px}.volume-list,.service-port-list{display:grid;gap:8px}.volume-row{display:grid;grid-template-columns:minmax(160px,1fr) minmax(120px,1fr) auto 30px;align-items:center;gap:8px;padding:8px;border:1px solid var(--border-muted);border-radius:var(--radius-control);background:var(--surface-subtle)}.volume-row .check-row{margin:0;white-space:nowrap}@media(max-width:640px){.page-header,.section-heading,.endpoint-row,.dependency-row{align-items:stretch;flex-direction:column}.page-header{align-items:flex-start}.page-header>.btn{width:100%}.volume-row{grid-template-columns:minmax(0,1fr) minmax(0,1fr) auto}.workload-kind-row{align-items:stretch;flex-direction:column}.workload-kind-row .form-select{width:100%}}
.editor-modal{width:min(1180px,calc(100vw - 32px));padding:0;overflow:hidden}.editor-modal{display:flex;flex-direction:column;max-height:calc(100dvh - 32px)}
.editor-header{display:flex;align-items:flex-start;justify-content:space-between;gap:var(--space-16);padding:var(--space-20) var(--space-24);border-bottom:1px solid var(--border-muted)}
.editor-header .modal-title{margin:0}.editor-header p{margin:5px 0 0;color:var(--text-secondary);font-size:12px}.editor-header .check-row{margin:0;white-space:nowrap}
.template-editor-layout{display:grid;grid-template-columns:180px minmax(0,1fr);height:min(500px,calc(100dvh - 210px));min-height:0}
.editor-nav{display:flex;flex-direction:column;gap:4px;overflow-y:auto;padding:var(--space-12);border-right:1px solid var(--border-muted);background:var(--surface-subtle)}
.editor-nav button{display:flex;flex-direction:column;gap:5px;min-height:58px;padding:10px;border:1px solid transparent;border-radius:var(--radius-control);background:transparent;color:var(--text-secondary);font-size:12px;font-weight:600;text-align:left;cursor:pointer}
.editor-nav button small{max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:var(--text-secondary);font-size:10px;font-weight:400}
.editor-nav button:not(.active):hover{color:var(--text-primary);text-decoration:underline;text-underline-offset:3px}
.editor-nav button.active{border-color:var(--border);background:var(--surface-raised);color:var(--action-primary)}
.editor-nav button:focus-visible{outline:2px solid var(--focus);outline-offset:-2px}
.template-editor-form{min-width:0;min-height:0;overflow-y:auto;overscroll-behavior:contain}
.editor-section{max-width:900px;padding:var(--space-24)}
.editor-section-heading{margin-bottom:var(--space-20)}
.editor-section-heading h3{margin:0;color:var(--text-primary);font-size:16px;line-height:1.5}
.template-field-group{display:grid;grid-template-columns:minmax(0,1fr);gap:var(--space-12)}
.template-field-group + .template-field-group{margin-top:var(--space-20);padding-top:var(--space-16);border-top:1px solid var(--border-muted)}
.template-group-heading{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:var(--space-8)}
.template-field-group h4,.template-group-heading h4{margin:0;color:var(--text-primary);font-size:13px;line-height:1.5}
.template-field-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));align-items:start;gap:var(--space-12) var(--space-16)}
.template-field-grid.image-fields{grid-template-columns:minmax(0,2fr) minmax(0,1fr)}
.template-field-group .form-group{min-width:0;margin:0}
.template-field-group .form-label{margin-bottom:var(--space-4)}
.template-field-group .form-hint{display:block;margin:0;color:var(--text-secondary);font-size:12px;line-height:1.5}
.template-field-group .form-group .form-hint,.template-group-heading .form-hint{margin-top:var(--space-4)}
.template-field-group .form-select,.template-field-group .form-input{width:100%;min-width:0}
.optional-label{margin-left:4px;color:var(--text-secondary);font-size:11px;font-weight:400}
.startup-hint{margin:0 0 var(--space-16);font-size:12px}
#template-deployment .value-list{margin-top:var(--space-8)}
.template-probe .check-row{margin:0 0 var(--space-8)}
.probe-fields{display:grid;grid-template-columns:minmax(72px,1fr) minmax(0,2fr);gap:var(--space-8)}
.template-network-toggle{min-height:36px;margin:0}
.service-port-list{--port-columns:minmax(112px,1.35fr) minmax(74px,.7fr) repeat(2,minmax(90px,1fr)) 34px;overflow-x:auto}
.service-port-list.with-node-port{--port-columns:minmax(112px,1.35fr) minmax(74px,.7fr) repeat(3,minmax(90px,1fr)) 34px}
#template-network .service-port-headings,#template-network .service-port-row{display:grid;grid-template-columns:var(--port-columns);align-items:center;gap:8px;padding:0 8px;min-width:448px}
#template-network .with-node-port .service-port-headings,#template-network .with-node-port .service-port-row{min-width:550px}
#template-network .service-port-headings{color:var(--text-secondary);font-size:11px}
#template-network .service-port-row{padding-block:8px}
.editor-actions{flex:none;margin:0;padding:var(--space-16) var(--space-24);border-top:1px solid var(--border-muted);background:var(--surface-raised)}
.editor-save-hint{margin-right:auto;color:var(--text-secondary);font-size:11px}
@media(max-width:760px){
.editor-modal{width:calc(100vw - 16px);max-height:calc(100dvh - 16px)}.editor-header{padding:var(--space-16)}
.template-editor-layout{grid-template-columns:minmax(0,1fr);grid-template-rows:auto minmax(0,1fr);height:calc(100dvh - 190px)}
.editor-nav{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:4px;overflow:visible;padding:8px;border-right:0;border-bottom:1px solid var(--border-muted)}
.editor-nav button{flex:none;min-height:36px;padding:8px 6px;align-items:center;justify-content:center;text-align:center}.editor-nav button small{display:none}
.editor-section{padding:var(--space-16)}.editor-actions{padding:var(--space-12) var(--space-16)}.editor-save-hint{display:none}
}
@media(max-width:520px){.template-field-grid,.template-field-grid.image-fields{grid-template-columns:minmax(0,1fr)}}
.storage-volume-section{border-bottom:1px solid var(--border-muted);padding:var(--space-12) 0}
.storage-volume-heading{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:var(--space-8);margin-bottom:var(--space-8)}
.storage-volume-heading h4{margin:0;color:var(--text-primary);font-size:13px}
.storage-volume-heading small{margin-left:6px;color:var(--text-muted);font-size:11px;font-weight:400}
.storage-volume-empty{margin:0;color:var(--text-secondary);font-size:12px;line-height:1.6}
.value-list{display:grid;gap:8px}.value-row{display:grid;align-items:center;gap:8px;padding:8px;border:1px solid var(--border-muted);border-radius:var(--radius-control);background:var(--surface-subtle)}.value-row{grid-template-columns:minmax(0,1fr) 30px}.editor-section :deep(.unit-input){display:grid;grid-template-columns:minmax(0,1fr) 80px;gap:8px}.editor-section :deep(.unit-input .form-input),.editor-section :deep(.unit-input .form-select){min-width:0}@media(max-width:640px){.editor-section :deep(.unit-input){grid-template-columns:minmax(0,1fr) 72px}}
.capability-list{display:grid;gap:8px;max-width:520px}.capability-row{display:grid;grid-template-columns:minmax(0,1fr) 30px;gap:8px;align-items:center}.section-actions{margin-top:var(--space-12)}
.config-toggle-columns{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:var(--space-24);max-width:760px}.config-toggle-columns>div{display:grid;gap:4px}.config-toggle-columns strong{font-size:12px;color:var(--text-secondary)}.config-toggle-columns .check-row{margin:2px 0}@media(max-width:640px){.config-toggle-columns{grid-template-columns:1fr;gap:var(--space-12)}}
.service-port-row{border:1px solid var(--border-muted);border-radius:var(--radius-control);background:var(--surface-subtle)}
.restart-modal{width:min(480px,calc(100vw - 32px))}.restart-modal .form-hint{margin:10px 0 22px;line-height:1.6}
.delegation-modal{width:min(620px,100%)}.delegation-token{min-height:118px;resize:vertical;font-family:var(--font-mono);font-size:11px;line-height:1.55;word-break:break-all}.copy-notice{margin:8px 0 0;color:var(--success);font-size:12px}.form-error{margin:8px 0 0;color:var(--danger);font-size:12px}
.detail-heading{grid-column:1;grid-row:1;display:flex;min-width:0;flex-direction:column;justify-content:center;gap:8px}
.detail-context{display:flex;min-height:26px;align-items:center;gap:16px;color:var(--text-secondary);font-size:12px}
.detail-context .back-link{flex:none;margin-bottom:0}
.detail-title-placeholder{width:min(280px,65%);height:30px;border-radius:var(--radius-control);background:var(--surface-hover)}
.page-header.detail-tabs-header{display:grid;grid-template-columns:minmax(0,1fr) auto;grid-template-rows:minmax(76px,auto) 48px;column-gap:16px;row-gap:0;height:auto;min-height:124px;align-items:center}
.detail-tabs-header :deep(.page-title){min-width:0;margin:0;font-size:var(--tabbed-page-header-title-size);overflow-wrap:anywhere}
.detail-tabs-header :deep(.section-tabs-actions){grid-column:2;grid-row:1;margin:0}
.detail-tabs-header :deep(.section-tabs){grid-column:1/-1;grid-row:2;align-self:end;gap:26px;margin:0;overflow-x:auto}
.detail-tabs-header :deep(.section-tab){flex:none;padding-bottom:13px;white-space:nowrap}
.detail-tabs-header::after{bottom:0}
.detail-tab-card{margin-top:var(--space-16)}
.workspace-application-details .detail-tab-card{margin-top:0}
.detail-config-card .detail-section,.detail-access-card .detail-section{padding:18px 20px}
.detail-config-card .detail-section:first-child,.detail-access-card .detail-section:first-child{border-top:0}
.detail-card-toolbar{display:flex;min-height:62px;align-items:center;justify-content:space-between;gap:12px;padding:12px 20px;color:var(--text-primary);font-size:13px;font-weight:650}
.detail-count{color:var(--text-secondary);font-size:12px;font-weight:400;white-space:nowrap}
.detail-heading-actions{display:flex;align-items:center;justify-content:flex-end;flex-wrap:wrap;gap:8px;white-space:nowrap}
.domain-management-link{margin-top:8px}
.detail-table-wrap{padding:0 20px 12px}
.detail-release-table .release-version,.detail-release-table .release-template{max-width:160px}
.detail-release-table .release-image{max-width:clamp(180px,32vw,480px)}
.detail-access-card .endpoint-row{border:0;border-bottom:1px solid var(--border-muted);border-radius:0;background:transparent;padding:12px 0}
.detail-access-card .endpoint-row:last-child{border-bottom:0}
.deploy-webhook-status{display:flex;align-items:center;gap:var(--space-8);margin-bottom:var(--space-8);color:var(--text-primary);font-size:13px;font-weight:600}
.deploy-webhook-endpoint{display:flex;align-items:center;gap:var(--space-8)}
.deploy-webhook-endpoint .form-input{min-width:0;font-family:var(--font-mono);font-size:12px}
.deploy-webhook-endpoint .icon-button{flex:none}
.deploy-webhook-example{margin-top:var(--space-16);color:var(--text-secondary)}
.deploy-webhook-example pre,.deploy-webhook-secret{margin:var(--space-8) 0 0;padding:var(--space-12);border:1px solid var(--border-muted);border-radius:var(--radius-control);background:var(--surface-subtle);font:12px/1.6 var(--font-mono)}
.deploy-webhook-example pre{white-space:pre-wrap;overflow-wrap:anywhere}
.deploy-webhook-secret{display:block;overflow-wrap:anywhere}
@media(max-width:640px){.detail-context{gap:10px}.page-header.detail-tabs-header{grid-template-columns:minmax(0,1fr);grid-template-rows:auto auto 46px;padding-top:10px}.detail-heading{grid-row:1}.detail-tabs-header :deep(.section-tabs-actions){grid-column:1;grid-row:2;justify-self:start}.detail-tabs-header :deep(.section-tabs){grid-row:3;width:100%;gap:22px}.detail-config-card .detail-section,.detail-access-card .detail-section{padding:16px 14px}.detail-card-toolbar{padding:12px 14px}.detail-table-wrap{padding:0 14px 10px}}

.template-section .detail-table-wrap{padding:0}
.template-section .section-heading{align-items:center}
.template-table{min-width:760px;table-layout:fixed}
.template-name-column{width:24%}
.template-runtime-column{width:28%}
.template-table .table-action-column{width:190px}
.template-cell-content{display:flex;align-items:center;gap:var(--space-8)}
.template-cell-content .badge{flex:none}
.template-note{max-width:55%}
.template-version{flex:none;max-width:42%}
@media(max-width:640px){.template-section .section-heading{align-items:stretch}}
.template-database-facts { display: grid; }
.template-database-row { display: grid; grid-template-columns: minmax(0,1fr) minmax(0,1fr) auto; align-items: center; gap: var(--space-8); padding: var(--space-12) 0; border-bottom: 1px solid var(--border-muted); font-size: 12px; }
.template-database-identity, .template-database-scope { display: grid; min-width: 0; gap: 3px; }
.template-database-row span, .template-database-row code { overflow: hidden; color: var(--text-secondary); text-overflow: ellipsis; white-space: nowrap; }
.template-database-actions, .template-database-password-value { display: flex; align-items: center; gap: var(--space-4); min-width: 0; }
.template-database-password-value { grid-column: 1 / -1; }
@media(max-width:760px) { .template-database-row { grid-template-columns: repeat(2, minmax(0,1fr)); } .template-database-actions { grid-column: 1 / -1; } }

.application-setting-group{padding:var(--space-16) 0}
.application-setting-group:first-child{padding-top:0}
.application-setting-group + .application-setting-group{border-top:1px solid var(--border-muted)}
.application-setting-group h3{margin:0 0 var(--space-8);font-size:13px}
.application-setting-group .section-heading{flex-direction:row;align-items:flex-start}
.application-setting-group .section-heading>.btn{flex:none}
.application-setting-group .settings-empty{min-height:64px}
.settings-workload-row{display:flex;align-items:center;gap:8px;margin-top:var(--space-12)}
.settings-workload-row .form-select{flex:1;min-width:0}
.settings-workload-row>.btn{flex:none}
.workload-migration-summary{font-size:13px;font-weight:600}
.config-dependencies{font-size:12px;color:var(--text-secondary)}
.config-dependencies>summary{display:list-item;cursor:pointer}
.config-dependencies>summary .badge{margin-left:8px}
.config-dependencies .section-heading{margin-top:var(--space-16)}
.workload-editor .form-hint{margin:0 0 var(--space-16);line-height:1.6}
</style>
