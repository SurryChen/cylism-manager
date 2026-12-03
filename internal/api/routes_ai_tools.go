package api

import (
	"errors"
	"net/http"

	"github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/integration/aitools"
	"github.com/gin-gonic/gin"
)

func registerAIToolSettingsRoutes(api *gin.RouterGroup, service *aitools.Service) {
	settings := api.Group("/settings/cylism-ai-tools", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if shared.UserID(c) == 0 {
			shared.Unauthorized(c, "请先登录")
			c.Abort()
			return
		}
		c.Next()
	})
	settings.GET("", func(c *gin.Context) {
		view, err := service.Settings(c.Request.Context())
		if err != nil {
			shared.DBError(c, "读取 Cylism AI 工具配置失败")
			return
		}
		shared.Success(c, view)
	})
	settings.PUT("", func(c *gin.Context) {
		var in aitools.SettingsInput
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		if err := c.ShouldBindJSON(&in); err != nil {
			shared.BadRequest(c, "工具配置格式无效")
			return
		}
		var invalid aitools.InvalidInput
		view, err := service.Save(c.Request.Context(), in)
		switch {
		case err == nil:
			shared.Success(c, view)
		case errors.Is(err, aitools.ErrConflict):
			shared.Error(c, http.StatusConflict, shared.CodeConflict, err.Error())
		case errors.As(err, &invalid):
			shared.BadRequest(c, invalid.Error())
		default:
			shared.DBError(c, "保存 Cylism AI 工具配置失败")
		}
	})
}
