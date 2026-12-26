package store

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

func projectArchived(tx *gorm.DB, projectID uint) (bool, error) {
	var count int64
	err := tx.Model(&model.Product{}).
		Where("project_id = ? AND stage = ?", projectID, model.ProductStageArchived).
		Count(&count).Error
	return count > 0, err
}

func ensureProjectNotArchived(tx *gorm.DB, projectID uint) error {
	archived, err := projectArchived(tx, projectID)
	if err != nil {
		return err
	}
	if archived {
		return model.ErrProjectArchived
	}
	return nil
}

func (s *Store) IsProjectArchived(projectID uint) (bool, error) {
	return projectArchived(s.db, projectID)
}

func (s *Store) HasPendingDatabaseOperationForApplication(applicationID uint) (bool, error) {
	return pendingDatabaseOperation(s.db, applicationID)
}

func pendingDatabaseOperation(tx *gorm.DB, applicationID uint) (bool, error) {
	var templateIDs []uint
	if err := tx.Model(&model.ApplicationDeploymentTemplate{}).
		Where("application_id = ?", applicationID).
		Pluck("id", &templateIDs).Error; err != nil {
		return false, err
	}
	if len(templateIDs) == 0 {
		return false, nil
	}
	resources := make([]string, 0, len(templateIDs))
	for _, id := range templateIDs {
		resources = append(resources, fmt.Sprintf("template:%d", id))
	}
	var count int64
	err := tx.Model(&model.DatabaseOperationLock{}).Where("resource IN ?", resources).Count(&count).Error
	return count > 0, err
}

func applicationHasRuntimeState(tx *gorm.DB, applicationID uint) (bool, error) {
	var releases, endpoints int64
	if err := tx.Model(&model.Release{}).Where("application_id = ?", applicationID).Count(&releases).Error; err != nil {
		return false, err
	}
	if releases > 0 {
		return true, nil
	}
	err := tx.Model(&model.ApplicationEndpoint{}).Where("application_id = ?", applicationID).Count(&endpoints).Error
	return endpoints > 0, err
}

func ensureNoActiveApplicationOperations(tx *gorm.DB, applicationID uint) error {
	if err := ensureNoNamespaceMaintenance(tx, applicationID); err != nil {
		if err == model.ErrApplicationNamespaceMaintenanceActive {
			return model.ErrApplicationUninstallActive
		}
		return err
	}
	var activeReleases int64
	if err := tx.Model(&model.Release{}).
		Where("application_id = ? AND status NOT IN ?", applicationID, []string{
			model.ReleaseStatusSucceeded, model.ReleaseStatusFailed, model.ReleaseStatusRolledBack,
		}).
		Count(&activeReleases).Error; err != nil {
		return err
	}
	if activeReleases > 0 {
		return model.ErrApplicationUninstallActive
	}
	pending, err := pendingDatabaseOperation(tx, applicationID)
	if err != nil {
		return err
	}
	if pending {
		return model.ErrApplicationUninstallActive
	}
	return nil
}

// MarkApplicationUninstalled records the durable state after application-owned
// Kubernetes resources have been removed. History, endpoints and bindings stay
// intact for audit and a later redeploy.
func (s *Store) MarkApplicationUninstalled(applicationID uint, at time.Time) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var app model.Application
		if err := tx.First(&app, applicationID).Error; err != nil {
			return err
		}
		if err := ensureProjectNotArchived(tx, app.ProjectID); err != nil {
			return err
		}
		if app.UninstalledAt != nil {
			return nil
		}
		if err := ensureNoActiveApplicationOperations(tx, applicationID); err != nil {
			return err
		}
		return tx.Model(&model.Application{}).Where("id = ?", applicationID).Update("uninstalled_at", at).Error
	})
}

func ensureProjectCanArchive(tx *gorm.DB, projectID uint) error {
	var apps []model.Application
	if err := tx.Where("project_id = ?", projectID).Order("name asc, id asc").Find(&apps).Error; err != nil {
		return err
	}
	blocked := make([]string, 0)
	for i := range apps {
		if apps[i].UninstalledAt != nil {
			continue
		}
		runtime, err := applicationHasRuntimeState(tx, apps[i].ID)
		if err != nil {
			return err
		}
		if runtime {
			blocked = append(blocked, apps[i].Name)
		}
	}
	if len(blocked) > 0 {
		sort.Strings(blocked)
		return fmt.Errorf("%w：%s", model.ErrProjectArchiveBlocked, strings.Join(blocked, "、"))
	}
	return nil
}

// ArchiveProjectWorkspace moves the project's product workspace into the
// archived list only after every deployed application has been uninstalled.
func (s *Store) ArchiveProjectWorkspace(ownerID, projectID uint) (*model.Product, error) {
	var productID uint
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var project model.Project
		if err := tx.First(&project, projectID).Error; err != nil {
			return err
		}
		if ownerID != 0 && project.OwnerID != 0 && project.OwnerID != ownerID {
			return gorm.ErrRecordNotFound
		}
		var product model.Product
		if err := tx.Where("project_id = ?", projectID).First(&product).Error; err != nil {
			return err
		}
		productID = product.ID
		if product.Stage == model.ProductStageArchived {
			return nil
		}
		if err := ensureProjectCanArchive(tx, projectID); err != nil {
			return err
		}
		now := time.Now()
		return tx.Model(&model.Product{}).Where("id = ?", product.ID).Updates(map[string]interface{}{
			"stage": model.ProductStageArchived, "archived_at": now,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	var product model.Product
	if err := s.db.First(&product, productID).Error; err != nil {
		return nil, err
	}
	return &product, nil
}
