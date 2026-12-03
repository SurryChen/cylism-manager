package applicationapi

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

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
		var request struct {
			Name      string `json:"name"`
			Version   int    `json:"version"`
			Arguments struct {
				ApplicationID uint `json:"application_id"`
			} `json:"arguments"`
		}
		body := http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
		decoder := json.NewDecoder(body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil || decoder.Decode(&struct{}{}) != io.EOF ||
			request.Arguments.ApplicationID == 0 || request.Version != aitools.Version {
			c.Status(http.StatusBadRequest)
			return
		}
		id := request.Arguments.ApplicationID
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
		default:
			c.Status(http.StatusNotFound)
		}
	}
}
