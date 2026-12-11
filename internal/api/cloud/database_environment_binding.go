package cloud

import (
	"errors"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// GetEnvironmentDatabaseBinding is retained temporarily to preselect the
// historical environment default while applications are moved to template
// bindings. No new environment-level binding can be created through the API.
func (h *DatabaseHandler) GetEnvironmentDatabaseBinding(c *gin.Context) {
	environmentID, err := apiShared.ParseID(c.Param("environmentID"))
	if err != nil {
		apiShared.BadRequest(c, "环境 ID 无效")
		return
	}
	var environment model.Environment
	if err = h.store.DB().First(&environment, environmentID).Error; err != nil {
		apiShared.NotFound(c, "应用环境不存在")
		return
	}
	var binding model.EnvironmentDatabaseBinding
	if err = h.store.DB().Where("environment_id = ?", environmentID).First(&binding).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		apiShared.Success(c, gin.H{"environment_id": environment.ID, "instance": nil})
		return
	} else if err != nil {
		apiShared.DBError(c, "读取旧环境数据库默认项失败")
		return
	}
	var instance model.DatabaseInstance
	if err = h.store.DB().First(&instance, binding.InstanceID).Error; err != nil {
		apiShared.DBError(c, "读取旧环境数据库默认项失败")
		return
	}
	apiShared.Success(c, gin.H{"environment_id": environment.ID, "instance": instance, "legacy_default": true})
}
