package applicationapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/SurryChen/cylism-ai-sdk-go/approval"
	"github.com/cylism/cylism-manager/internal/integration/aitools"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/gin-gonic/gin"
)

func (h *ApplicationHandler) AIToolHandler(service *aitools.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		scope, allowed, err := service.Authenticate(c.Request.Context(), c.GetHeader("Authorization"))
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if !allowed {
			c.Status(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10))
		var request approval.Request
		var arguments struct {
			ApplicationID uint  `json:"application_id"`
			ReleaseID     *uint `json:"release_id"`
		}
		if err != nil || !decodeAIToolJSON(body, &request) || !decodeAIToolJSON(request.Arguments, &arguments) ||
			arguments.ApplicationID == 0 || request.Version != aitools.Version {
			c.Status(http.StatusBadRequest)
			return
		}
		if request.Name == aitools.ReleaseStatus {
			if arguments.ReleaseID == nil || *arguments.ReleaseID == 0 {
				c.Status(http.StatusBadRequest)
				return
			}
		} else if arguments.ReleaseID != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		if request.Name != aitools.AppRestart && (c.GetHeader(approval.PreviewHeader) != "" || c.GetHeader(approval.Header) != "") {
			c.Status(http.StatusBadRequest)
			return
		}
		id := arguments.ApplicationID
		if !scope.Allows(id) {
			c.Status(http.StatusForbidden)
			return
		}
		ctx := c.Request.Context()
		switch request.Name {
		case aitools.AppStatus:
			app, err := h.queries.GetApplication(id)
			if err != nil {
				c.Status(http.StatusNotFound)
				return
			}
			releases, _, err := h.queries.ListReleasesPage([]uint{id}, 10, 0)
			if err != nil {
				c.Status(http.StatusServiceUnavailable)
				return
			}
			status := h.runtimeInfos(ctx, []model.Application{*app}, map[uint][]model.Release{id: releases})[id]
			c.JSON(http.StatusOK, gin.H{
				"application_id": id, "status": status.Status, "desired_replicas": status.DesiredReplicas,
				"ready_replicas": status.ReadyReplicas, "latest_release": status.LatestRelease,
			})
		case aitools.AppPods:
			scoped, app, err := h.forApplication(ctx, id)
			if err != nil || scoped.kubernetes == nil || !scoped.kubernetes.KubernetesAvailable() {
				c.Status(http.StatusServiceUnavailable)
				return
			}
			pods, err := scoped.managedApplicationPods(ctx, app)
			if err != nil {
				c.Status(http.StatusServiceUnavailable)
				return
			}
			items := make([]applicationPodInfo, 0, min(200, len(pods)))
			for _, pod := range pods[:min(200, len(pods))] {
				items = append(items, summarizeApplicationPod(pod, app.Environment.Namespace))
			}
			c.JSON(http.StatusOK, gin.H{"application_id": id, "pods": items, "truncated": len(pods) > len(items)})
		case aitools.AppReleases:
			releases, _, err := h.queries.ListReleasesPage([]uint{id}, 10, 0)
			if err != nil {
				c.Status(http.StatusServiceUnavailable)
				return
			}
			type summary struct {
				applicationReleaseSummary
				CreatedAt time.Time `json:"created_at"`
			}
			items := make([]summary, 0, len(releases))
			for _, release := range releases {
				items = append(items, summary{applicationReleaseSummary{
					ID: release.ID, Sequence: release.Sequence, Version: release.Version, Status: release.Status,
				}, release.CreatedAt})
			}
			c.JSON(http.StatusOK, gin.H{"application_id": id, "releases": items})
		case aitools.ReleaseStatus:
			release, err := h.resources.GetRelease(*arguments.ReleaseID)
			if err != nil || release.ApplicationID != id {
				c.Status(http.StatusNotFound)
				return
			}
			c.JSON(http.StatusOK, aiReleaseStatus(release))
		case aitools.AppRestart:
			h.handleAIRestart(c, scope, request, body, id)
		default:
			c.Status(http.StatusNotFound)
		}
	}
}

func decodeAIToolJSON(raw []byte, dest any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dest) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func aiReleaseStatus(release *model.Release) gin.H {
	return gin.H{
		"application_id": release.ApplicationID, "release_id": release.ID, "sequence": release.Sequence,
		"status": release.Status, "version": release.Version,
		"created_at": release.CreatedAt, "completed_at": release.CompletedAt,
		"release_path": fmt.Sprintf("/applications/%d/releases/%d", release.ApplicationID, release.ID),
	}
}

func (h *ApplicationHandler) handleAIRestart(c *gin.Context, scope aitools.Authorization, request approval.Request, body []byte, id uint) {
	if !scope.AllowsRestart(id) {
		c.Status(http.StatusForbidden)
		return
	}
	previewHeader := c.Request.Header.Values(approval.PreviewHeader)
	approvalHeader := c.Request.Header.Values(approval.Header)
	preview, credential := c.GetHeader(approval.PreviewHeader), c.GetHeader(approval.Header)
	if len(previewHeader) > 1 || len(approvalHeader) > 1 ||
		len(previewHeader) > 0 && (preview != "1" || len(approvalHeader) > 0) {
		c.Status(http.StatusBadRequest)
		return
	}
	var claims approval.Claims
	if preview == "" {
		var err error
		claims, err = scope.VerifyApproval(credential, request, body)
		if err != nil {
			c.Status(http.StatusForbidden)
			return
		}
	}
	ctx := c.Request.Context()
	app, err := h.queries.GetApplication(id)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	if preview == "1" {
		target, err := h.releaseWorkflow().PreviewApprovedRestart(app, scope.SettingsDigest())
		if err != nil {
			c.Status(http.StatusConflict)
			return
		}
		c.JSON(http.StatusOK, approval.Preview{
			Title:   "滚动重启应用",
			Binding: target.Binding,
			Details: []approval.Detail{
				{Label: "应用", Value: fmt.Sprintf("%s (#%d)", app.Name, app.ID)},
				{Label: "环境", Value: fmt.Sprintf("%s (%s · 集群 #%d)", app.Environment.Name, app.Environment.Namespace, app.Environment.ClusterID)},
				{Label: "镜像", Value: target.Image},
				{Label: "参考发布", Value: fmt.Sprintf("#%d · %s", target.SourceReleaseID, target.Version)},
				{Label: "默认上线模板", Value: fmt.Sprintf("%s · 修订 %d", target.Template, target.TemplateRevision)},
				{Label: "计划副本数", Value: fmt.Sprint(target.Replicas)},
				{Label: "执行范围", Value: "按上述模板重新部署，使用最近成功发布的镜像，不运行数据库迁移。"},
			},
		})
		return
	}
	fingerprint, _ := json.Marshal([]string{claims.BodySHA256, claims.PreviewBinding, claims.RunID, claims.Approver})
	operation := model.ApprovedRestart{
		Source: claims.Audience, OperationID: claims.OperationID, RunID: claims.RunID, Approver: claims.Approver,
		OperationKey:   model.ApprovalDigest(claims.Audience + "\x00" + claims.OperationID),
		RequestDigest:  model.ApprovalDigest(string(fingerprint)),
		PreviewBinding: claims.PreviewBinding, SettingsDigest: scope.SettingsDigest(),
	}
	scoped, err := h.forCluster(ctx, app.Environment.ClusterID)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	release, err := scoped.releaseWorkflow().RequestApprovedRestart(ctx, app, operation)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrApprovedRestartStale), errors.Is(err, model.ErrApprovedRestartConflict),
			errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive):
			c.Status(http.StatusConflict)
		default:
			c.Status(http.StatusServiceUnavailable)
		}
		return
	}
	c.JSON(http.StatusAccepted, aiReleaseStatus(release))
}
