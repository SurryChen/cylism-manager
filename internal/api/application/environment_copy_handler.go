package applicationapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
)

type environmentCopyCluster interface {
	PlanApplicationEnvironmentCopy(context.Context, k8s.ApplicationNamespaceMove, []model.ApplicationEndpoint) (*k8s.ApplicationNamespaceMaintenancePlan, error)
	StageApplicationEnvironmentCopy(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string, bool) (k8s.ApplicationNamespaceMoveStatus, error)
	PrepareApplicationEnvironmentCopyRoute(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string, bool) (k8s.EnvironmentCopyRouteStatus, error)
	RouteApplicationEnvironmentCopy(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string, string) (bool, error)
	FinalizeApplicationEnvironmentCopyRoute(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) (bool, error)
	CancelApplicationEnvironmentCopy(context.Context, k8s.ApplicationNamespaceMove, *k8s.ApplicationNamespaceMaintenancePlan, string) error
}

func (d *kubernetesDependencies) environmentCopyCluster() environmentCopyCluster {
	return d.namespaceMover
}

type environmentCopyItem struct {
	ID           uint     `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version,omitempty"`
	Phase        string   `json:"phase,omitempty"`
	Error        string   `json:"error,omitempty"`
	CutoverError string   `json:"cutover_error"`
	ConfigMaps   []string `json:"config_maps,omitempty"`
	Secrets      []string `json:"secrets,omitempty"`
	Routes       []string `json:"routes,omitempty"`
	Revision     string   `json:"revision,omitempty"`
	Ready        bool     `json:"ready"`
	RouteReady   bool     `json:"route_ready"`
	LegacyRoute  bool     `json:"legacy_route"`
	Running      bool     `json:"running"`
}

type environmentCopySelection struct {
	ID       uint   `json:"id"`
	Revision string `json:"revision"`
}

func (h *ApplicationHandler) CopyEnvironment(c *gin.Context) {
	projectID, sourceID, ok := h.environmentRouteIDs(c)
	if !ok {
		return
	}
	owner := apiShared.UserID(c)
	project, err := h.queries.GetProject(projectID)
	if err != nil || owner == 0 || project.OwnerID != owner {
		apiShared.NotFound(c, "项目不存在")
		return
	}
	source, err := h.queries.ResolveEnvironment(projectID, sourceID)
	if err != nil || source.ClusterID == 0 {
		apiShared.NotFound(c, "来源环境不存在或尚未绑定集群")
		return
	}
	var input struct {
		TargetID  uint                       `json:"target_environment_id" binding:"required"`
		Action    string                     `json:"action" binding:"required,oneof=check prepare prepare_route switch rollback adopt cancel"`
		Apps      []environmentCopySelection `json:"applications"`
		Confirmed bool                       `json:"confirmed"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.TargetID == source.ID || (input.Action != "check" && (!input.Confirmed || len(input.Apps) == 0 || len(input.Apps) > 20)) {
		apiShared.BadRequest(c, "请选择不同的目标环境和要操作的应用，并确认操作")
		return
	}
	target, err := h.queries.ResolveEnvironment(projectID, input.TargetID)
	if err != nil || target.ClusterID != source.ClusterID || target.Namespace == source.Namespace {
		apiShared.Conflict(c, "目标必须是同项目、同集群下不同命名空间的环境")
		return
	}
	for _, env := range []*model.Environment{source, target} {
		if err := h.applications.EnsureNamespaceAvailable(env.Namespace, env.ID, env.ClusterID); err != nil {
			apiShared.Conflict(c, "环境命名空间冲突")
			return
		}
	}
	scoped, err := h.forCluster(c.Request.Context(), source.ClusterID)
	if err != nil {
		apiShared.K8sUnavailable(c)
		return
	}
	adapter, ok := scoped.kubernetes.(interface{ environmentCopyCluster() environmentCopyCluster })
	if !ok {
		apiShared.K8sUnavailable(c)
		return
	}
	for _, env := range []*model.Environment{source, target} {
		namespace, err := scoped.namespaces().GetNamespace(c.Request.Context(), env.Namespace)
		if err != nil || namespace.Status.Phase != corev1.NamespaceActive || namespace.DeletionTimestamp != nil ||
			namespace.Labels["cylism.io/project-id"] != strconv.FormatUint(uint64(projectID), 10) {
			apiShared.Conflict(c, fmt.Sprintf("请先同步项目的命名空间 %s，并确认其处于就绪状态", env.Namespace))
			return
		}
	}
	apps, err := h.queries.ListApplications(projectID, source.ID)
	if err != nil {
		apiShared.DBError(c, "读取环境应用失败")
		return
	}
	byID := make(map[uint]model.Application, len(apps))
	for _, app := range apps {
		if app.OwningProjectID() == projectID {
			byID[app.ID] = app
		}
	}
	items := make([]environmentCopyItem, 0, len(byID))
	if input.Action == "check" {
		for _, app := range apps {
			if _, ok := byID[app.ID]; ok {
				items = append(items, scoped.copyEnvironmentApplication(c.Request.Context(), adapter.environmentCopyCluster(), app, *target, owner, input.Action, ""))
			}
		}
	} else {
		seen := map[uint]bool{}
		for _, selected := range input.Apps {
			if _, ok := byID[selected.ID]; !ok || seen[selected.ID] {
				apiShared.Conflict(c, "所选应用不在来源环境或重复选择，请刷新")
				return
			}
			seen[selected.ID] = true
		}
		for _, selected := range input.Apps {
			items = append(items, scoped.copyEnvironmentApplication(c.Request.Context(), adapter.environmentCopyCluster(), byID[selected.ID], *target, owner, input.Action, selected.Revision))
		}
	}
	apiShared.Success(c, items)
}

func (h *ApplicationHandler) copyEnvironmentApplication(ctx context.Context, client environmentCopyCluster, app model.Application, target model.Environment, owner uint, action, revision string) (item environmentCopyItem) {
	item = environmentCopyItem{ID: app.ID, Name: app.Name}
	fail := func(err error) environmentCopyItem {
		item.Error = err.Error()
		return item
	}
	async := false
	if action != "check" {
		if _, busy := namespaceMaintenanceWorkers.LoadOrStore(app.ID, true); busy {
			return fail(fmt.Errorf("应用已有运行环境操作正在执行"))
		}
		defer func() {
			if !async {
				namespaceMaintenanceWorkers.Delete(app.ID)
			}
		}()
	}
	task, err := h.applications.GetApplicationNamespaceMaintenance(app.ID)
	if err != nil {
		return fail(fmt.Errorf("读取迁移检查点失败"))
	}
	if task != nil && (!task.Parallel || task.OwnerID != owner || task.SourceEnvironmentID != app.EnvironmentID || task.TargetEnvironmentID != target.ID) {
		return fail(fmt.Errorf("应用已有其他迁移，需先完成或取消"))
	}
	if task != nil {
		item.Phase, item.Error = task.Phase, task.Detail
		if action == "check" {
			_, item.Running = namespaceMaintenanceWorkers.Load(app.ID)
			if item.Running {
				return item
			}
		}
	}
	release, err := h.applications.GetLatestSuccessfulRelease(app.ID)
	if err != nil {
		return fail(fmt.Errorf("应用暂无可迁移的成功发布"))
	}
	item.Version = release.Version
	move := model.ApplicationNamespaceMove{ApplicationID: app.ID, SourceEnvironmentID: app.EnvironmentID, TargetEnvironmentID: target.ID, OwnerID: owner, ReleaseID: release.ID, Parallel: true}
	if err := h.applications.CheckApplicationNamespaceMove(move); err != nil {
		return fail(err)
	}
	runtime := k8s.ApplicationNamespaceMove{ApplicationID: app.ID, Name: app.Name, SourceSequence: release.Sequence,
		SourceProjectID: app.ProjectID, SourceEnvironmentID: app.EnvironmentID, SourceNamespace: app.Environment.Namespace,
		TargetProjectID: target.ProjectID, TargetNamespace: target.Namespace, TargetEnvironmentID: target.ID}

	var plan *k8s.ApplicationNamespaceMaintenancePlan
	certificates := make(map[string]string)
	if err := h.validateEnvironmentCopyEndpoints(app, certificates); err != nil && action != "rollback" && action != "cancel" {
		return fail(err)
	}
	if task == nil || action == "adopt" || action == "switch" || action == "prepare_route" {
		if err := h.namespaceMoveDependencies(&app, &target, release, &move); err != nil {
			return fail(err)
		}
	}
	for _, endpoint := range app.Endpoints {
		path := endpoint.Path
		if path == "" {
			path = "/"
		}
		item.Routes = append(item.Routes, endpoint.Domain+path)
	}
	if task == nil {
		if action != "check" && action != "prepare" {
			return fail(fmt.Errorf("应用尚未预配"))
		}
		plan, err = client.PlanApplicationEnvironmentCopy(ctx, runtime, app.Endpoints)
		if err != nil {
			return fail(err)
		}
	} else if task.ReleaseID != release.ID || json.Unmarshal([]byte(task.Plan), &plan) != nil || plan == nil {
		return fail(fmt.Errorf("源发布记录或迁移检查点已变化"))
	}
	item.ConfigMaps, item.Secrets = plan.ConfigMaps, plan.Secrets
	raw, err := json.Marshal(plan)
	if err != nil {
		return fail(fmt.Errorf("无法保存迁移计划"))
	}
	data, _ := json.Marshal(runtime)
	runtime.CertificatesBySecret = certificates
	revisionFor := func(task *model.ApplicationNamespaceMaintenance) string {
		var state string
		if task != nil {
			state = "|" + markerForEnvironmentCopy(task) + "|" + task.Phase
		}
		hash := sha256.New()
		hash.Write(data)
		hash.Write(raw)
		hash.Write([]byte(state))
		return hex.EncodeToString(hash.Sum(nil))
	}
	item.Revision = revisionFor(task)
	if action != "check" && revision != item.Revision {
		return fail(fmt.Errorf("预检结果已变化，请刷新后重试"))
	}
	readRoute := func(marker string, prepare bool) {
		status, err := client.PrepareApplicationEnvironmentCopyRoute(ctx, runtime, plan, marker, prepare)
		item.RouteReady, item.LegacyRoute = status.Prepared, status.Legacy
		if err != nil {
			item.CutoverError = err.Error()
		}
	}
	if task == nil {
		if action == "check" {
			readRoute("", false)
			return item
		}
		task, err = h.applications.BeginApplicationNamespaceMaintenance(move, string(raw))
		if err != nil {
			return fail(err)
		}
	}
	save := func(phase string, cause error) environmentCopyItem {
		var detail string
		if cause != nil {
			detail = cause.Error()
		}
		if err := h.applications.UpdateApplicationNamespaceMaintenance(task, phase, detail); err != nil {
			return fail(fmt.Errorf("保存迁移检查点失败，请刷新后重试"))
		}
		item.Phase, item.Error, item.Revision = phase, detail, revisionFor(task)
		return item
	}
	item.Phase = task.Phase
	switch action {
	case "check":
		if task.Phase == model.NamespaceMoveCanceling {
			return item
		}
		status, err := client.StageApplicationEnvironmentCopy(ctx, runtime, plan, markerForEnvironmentCopy(task), false)
		if err != nil {
			return fail(err)
		}
		item.Ready = status.Ready
		readRoute(markerForEnvironmentCopy(task), false)
		return item
	case "prepare":
		if task.Phase == model.NamespaceMovePreparing {
			status, err := client.StageApplicationEnvironmentCopy(ctx, runtime, plan, markerForEnvironmentCopy(task), true)
			item.Ready = status.Ready
			if err != nil {
				return save(task.Phase, err)
			}
			if !status.Prepared {
				return save(task.Phase, fmt.Errorf("目标副本尚未完成预配，请重试"))
			}
			return save(model.NamespaceMovePrepared, nil)
		}
	case "prepare_route", "switch", "adopt":
		if (action == "adopt" && task.Phase != model.NamespaceMoveRouted) ||
			(action == "prepare_route" && task.Phase != model.NamespaceMovePrepared) ||
			(action == "switch" && task.Phase != model.NamespaceMovePrepared && task.Phase != model.NamespaceMoveSwitching) {
			break
		}
		marker := markerForEnvironmentCopy(task)
		status, err := client.StageApplicationEnvironmentCopy(ctx, runtime, plan, marker, false)
		item.Ready = status.Ready
		if err != nil {
			return fail(err)
		}
		if !status.Ready {
			return fail(fmt.Errorf("目标副本和 Service 就绪检查尚未通过"))
		}
		if action == "prepare_route" {
			item.Error = ""
			readRoute(marker, true)
			return item
		}
		readRoute(marker, false)
		if item.CutoverError != "" {
			return item
		}
		if !item.RouteReady {
			return fail(fmt.Errorf("请先准备目标环境的入口"))
		}
		if action == "switch" {
			if pending := save(model.NamespaceMoveSwitching, nil); pending.Error != "" {
				return pending
			}
			_, err := client.RouteApplicationEnvironmentCopy(ctx, runtime, plan, marker, "switch")
			if err != nil {
				return save(task.Phase, err)
			}
			return save(model.NamespaceMoveRouted, nil)
		}
		keepIngress, err := client.FinalizeApplicationEnvironmentCopyRoute(ctx, runtime, plan, marker)
		if err != nil {
			return fail(err)
		}
		move.KeepIngress = keepIngress
		move.MaintenanceID = task.ID
		if err := h.applications.AdoptApplicationNamespace(move); err != nil {
			return fail(err)
		}
		item.Phase, item.Error = "adopted", ""
		return item
	case "rollback":
		if task.Phase == model.NamespaceMoveRouted || task.Phase == model.NamespaceMoveSwitching {
			if pending := save(model.NamespaceMoveSwitching, nil); pending.Error != "" {
				return pending
			}
			if _, err := client.RouteApplicationEnvironmentCopy(ctx, runtime, plan, markerForEnvironmentCopy(task), "rollback"); err != nil {
				return save(task.Phase, err)
			}
			status, err := client.StageApplicationEnvironmentCopy(ctx, runtime, plan, markerForEnvironmentCopy(task), false)
			item.Ready = err == nil && status.Ready
			readRoute(markerForEnvironmentCopy(task), false)
			return save(model.NamespaceMovePrepared, nil)
		}
	case "cancel":
		if task.Phase == model.NamespaceMovePreparing || task.Phase == model.NamespaceMovePrepared || task.Phase == model.NamespaceMoveCanceling {
			if pending := save(model.NamespaceMoveCanceling, nil); pending.Error != "" {
				return pending
			}
			async = true
			go h.cancelEnvironmentCopy(context.WithoutCancel(ctx), client, runtime, plan, task)
			item.Running = true
			return item
		}
	}
	return fail(fmt.Errorf("当前迁移阶段不支持此操作"))
}

func markerForEnvironmentCopy(task *model.ApplicationNamespaceMaintenance) string {
	return strconv.FormatUint(uint64(task.ID), 10)
}

func (h *ApplicationHandler) cancelEnvironmentCopy(parent context.Context, client environmentCopyCluster, runtime k8s.ApplicationNamespaceMove, plan *k8s.ApplicationNamespaceMaintenancePlan, task *model.ApplicationNamespaceMaintenance) {
	defer namespaceMaintenanceWorkers.Delete(task.ApplicationID)
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	defer cancel()
	if err := client.CancelApplicationEnvironmentCopy(ctx, runtime, plan, markerForEnvironmentCopy(task)); err != nil {
		_ = h.applications.UpdateApplicationNamespaceMaintenance(task, task.Phase, err.Error())
		return
	}
	_ = h.applications.CancelApplicationNamespaceMaintenance(task)
}

func (h *ApplicationHandler) validateEnvironmentCopyEndpoints(app model.Application, certificates map[string]string) error {
	if app.WorkloadKind != "" && app.WorkloadKind != "deployment" {
		return fmt.Errorf("应用需要单独走维护迁移")
	}
	if len(app.Endpoints) == 0 {
		return fmt.Errorf("首版切流仅支持绑定了受管 HTTP 域名的应用")
	}
	for _, endpoint := range app.Endpoints {
		if !endpointUsesIngress(endpoint) || endpoint.DomainID == 0 || endpoint.ServicePort <= 0 ||
			(endpoint.Protocol != "" && !strings.EqualFold(endpoint.Protocol, "TCP")) ||
			(endpoint.Exposure != "" && endpoint.Exposure != "public") {
			return fmt.Errorf("存在非受管 HTTP 路由，需要单独迁移")
		}
		domain, err := h.resources.GetManagedDomain(endpoint.DomainID)
		if err != nil || !domain.Enabled || domain.EnvironmentID != app.EnvironmentID || domain.Namespace != app.Environment.Namespace ||
			domain.Hostname != endpoint.Domain || (endpoint.TLSEnabled && (domain.TLSSecretName == "" || domain.TLSSecretName != endpoint.TLSSecretName)) {
			return fmt.Errorf("域名 %s 的绑定或证书不一致", endpoint.Domain)
		}
		if endpoint.TLSEnabled && domain.CertificateName != "" {
			if previous := certificates[domain.TLSSecretName]; previous != "" && previous != domain.CertificateName {
				return fmt.Errorf("目标 TLS Secret %s 对应多个证书", domain.TLSSecretName)
			}
			certificates[domain.TLSSecretName] = domain.CertificateName
		}
	}
	return nil
}
