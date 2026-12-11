package cloud

import (
	"errors"
	"fmt"
	"sort"

	apiShared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/model"
	database "github.com/cylism/cylism-manager/internal/service/database"
	"github.com/cylism/cylism-manager/internal/service/database/operations"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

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
		apiShared.DBError(c, "读取环境数据库绑定失败")
		return
	}
	var instance model.DatabaseInstance
	if err = h.store.DB().First(&instance, binding.InstanceID).Error; err != nil {
		apiShared.DBError(c, "读取已绑定的数据库实例失败")
		return
	}
	apiShared.Success(c, gin.H{"environment_id": environment.ID, "instance": instance})
}

func (h *DatabaseHandler) queueEnvironmentDatabaseInitialization(c *gin.Context, environment model.Environment, instanceID uint) ([]model.DatabaseOperation, []string) {
	tasks := []model.DatabaseOperation{}
	warnings := []string{}
	if h.operations == nil || h.client == nil {
		return tasks, []string{"数据库任务服务暂不可用，环境已绑定。可重新保存绑定以启动应用数据库初始化"}
	}
	client, err := h.client(c.Request.Context(), environment.ClusterID)
	if err != nil {
		return tasks, []string{"读取应用集群失败，环境已绑定。可重新保存绑定后重试"}
	}
	nodes, err := database.DeploymentNodes(c.Request.Context(), client)
	if err != nil {
		return tasks, []string{"读取可执行数据库任务的节点失败，环境已绑定。可重新保存绑定后重试"}
	}
	allowedNodes := make([]string, 0, len(nodes))
	for _, node := range nodes {
		if node.DatabaseAllowed {
			allowedNodes = append(allowedNodes, node.Name)
		}
	}
	sort.Strings(allowedNodes)
	if len(allowedNodes) == 0 {
		return tasks, []string{"当前环境集群没有允许运行数据库任务的节点，环境已绑定。配置节点后重新保存绑定即可初始化"}
	}
	var applications []model.Application
	if err = h.store.DB().Where("environment_id = ?", environment.ID).Order("id").Find(&applications).Error; err != nil {
		return tasks, []string{"读取环境应用失败，环境已绑定。可重新保存绑定后重试"}
	}
	selected := make([]operations.ProvisionApplicationRequest, 0, len(applications))
	for _, app := range applications {
		var templates []model.ApplicationDeploymentTemplate
		if err = h.store.DB().Where("application_id = ? AND enabled = ?", app.ID, true).Order("id asc").Find(&templates).Error; err != nil {
			warnings = append(warnings, fmt.Sprintf("%s：读取上线模板失败", app.Name))
			continue
		}
		if len(templates) == 0 {
			warnings = append(warnings, fmt.Sprintf("%s：没有启用的上线模板，暂未初始化数据库", app.Name))
			continue
		}
		template := templates[0]
		var existing model.DatabaseBinding
		if err = h.store.DB().Where("template_id = ?", template.ID).First(&existing).Error; err == nil {
			if existing.InstanceID == instanceID {
				continue
			}
			warnings = append(warnings, fmt.Sprintf("%s：模板已有其他数据库绑定，请先迁移并解除旧绑定", app.Name))
			continue
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			warnings = append(warnings, fmt.Sprintf("%s：读取现有数据库绑定失败", app.Name))
			continue
		}
		selected = append(selected, operations.ProvisionApplicationRequest{ApplicationID: app.ID, TemplateID: template.ID})
	}
	if len(selected) == 0 {
		return tasks, warnings
	}
	task, queueErr := h.operations.Queue(c.Request.Context(), operations.Request{
		Kind: "provision", EnvironmentID: environment.ID, Applications: selected,
		EnvironmentDatabaseInstanceID: instanceID,
		Prefix:                        "DATABASE", NodeName: allowedNodes[0], UseExistingDatabase: true,
	})
	if queueErr != nil {
		warnings = append(warnings, "应用数据库初始化任务创建失败："+queueErr.Error())
	} else {
		tasks = append(tasks, *task)
	}
	return tasks, warnings
}

func (h *DatabaseHandler) SetEnvironmentDatabaseBinding(c *gin.Context) {
	environmentID, err := apiShared.ParseID(c.Param("environmentID"))
	if err != nil {
		apiShared.BadRequest(c, "环境 ID 无效")
		return
	}
	var request struct {
		InstanceID uint `json:"instance_id"`
	}
	if c.ShouldBindJSON(&request) != nil {
		apiShared.BadRequest(c, "环境数据库实例无效")
		return
	}
	var environment model.Environment
	if err = h.store.DB().First(&environment, environmentID).Error; err != nil {
		apiShared.NotFound(c, "应用环境不存在")
		return
	}
	if environment.ClusterID == 0 {
		apiShared.ValidationError(c, "请先为环境绑定 Kubernetes 集群")
		return
	}
	err = h.store.DB().Transaction(func(tx *gorm.DB) error {
		if err := operations.AssertUnlocked(tx, fmt.Sprintf("environment-database:%d", environment.ID)); err != nil {
			return err
		}
		var current model.EnvironmentDatabaseBinding
		err := tx.Where("environment_id = ?", environment.ID).First(&current).Error
		if request.InstanceID == 0 {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			return tx.Delete(&current).Error
		}
		var instance model.DatabaseInstance
		if e := tx.First(&instance, request.InstanceID).Error; e != nil {
			return fmt.Errorf("数据库实例不存在")
		}
		if instance.Status != "ready" && instance.Status != "registered" {
			return fmt.Errorf("数据库实例尚未就绪")
		}
		if instance.Mode == "external" && (instance.AdminUsername == "" || instance.EncryptedAdmin == "") {
			return fmt.Errorf("请先在数据库实例的管理凭据中保存已有管理账号，供平台创建应用数据库与授权")
		}
		if instance.Mode == "managed" && instance.ClusterID != environment.ClusterID {
			return fmt.Errorf("独立 MySQL 必须与应用环境位于同一集群")
		}
		if instance.ConnectionMode == "gateway" {
			var gateway model.DatabaseGateway
			if e := tx.Where("instance_id = ? AND cluster_id = ? AND status IN ?", instance.ID, environment.ClusterID, []string{"ready", "degraded"}).First(&gateway).Error; e != nil {
				return fmt.Errorf("数据库实例的私网网关尚未在应用环境集群就绪")
			}
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			var uses int64
			if e := tx.Model(&model.DatabaseBinding{}).Joins("JOIN applications ON applications.id = database_bindings.application_id").Where("applications.environment_id = ?", environment.ID).Count(&uses).Error; e != nil {
				return e
			}
			if uses > 0 {
				return fmt.Errorf("当前环境已有应用数据库账号绑定，不能更换实例。请先完成数据库迁移与应用切换")
			}
		} else if err == nil && current.InstanceID != instance.ID {
			var uses int64
			if e := tx.Model(&model.DatabaseBinding{}).Joins("JOIN applications ON applications.id = database_bindings.application_id").Where("applications.environment_id = ?", environment.ID).Count(&uses).Error; e != nil {
				return e
			}
			if uses > 0 {
				return fmt.Errorf("当前环境已有应用数据库账号绑定，不能更换实例。请先完成数据库迁移与应用切换")
			}
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Create(&model.EnvironmentDatabaseBinding{EnvironmentID: environment.ID, InstanceID: instance.ID}).Error
		}
		if err != nil {
			return err
		}
		current.InstanceID = instance.ID
		return tx.Save(&current).Error
	})
	if err != nil {
		apiShared.ValidationError(c, err.Error())
		return
	}
	var binding model.EnvironmentDatabaseBinding
	var instance *model.DatabaseInstance
	if request.InstanceID != 0 {
		if err = h.store.DB().Where("environment_id = ?", environment.ID).First(&binding).Error; err != nil {
			apiShared.DBError(c, "读取已保存的环境数据库绑定失败")
			return
		}
		var value model.DatabaseInstance
		if err = h.store.DB().First(&value, binding.InstanceID).Error; err != nil {
			apiShared.DBError(c, "读取数据库实例失败")
			return
		}
		instance = &value
	}
	tasks := []model.DatabaseOperation{}
	warnings := []string{}
	if instance != nil {
		tasks, warnings = h.queueEnvironmentDatabaseInitialization(c, environment, instance.ID)
	}
	apiShared.Success(c, gin.H{"environment_id": environment.ID, "instance": instance, "initialization_tasks": tasks, "initialization_warnings": warnings})
}
