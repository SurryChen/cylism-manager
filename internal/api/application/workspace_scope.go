package applicationapi

import (
	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/gin-gonic/gin"
)

// workspaceScope resolves the runtime environment. Applications always belong
// to the project of their environment, so the environment itself is the full
// scope; there is no separate management project.
func (h *ApplicationHandler) workspaceScope(c *gin.Context, projectID, environmentID uint) (*model.Environment, []model.Application, []string, bool) {
	environment, err := h.queries.ResolveEnvironment(projectID, environmentID)
	if err != nil {
		apiShared.ValidationError(c, "环境不属于所选项目")
		return nil, nil, nil, false
	}
	apps, err := h.queries.ListApplications(projectID, environmentID)
	if err != nil {
		apiShared.DBError(c, "读取应用失败")
		return nil, nil, nil, false
	}
	names := make([]string, 0, len(apps))
	for _, app := range apps {
		names = append(names, app.Name)
	}
	return environment, apps, names, true
}
