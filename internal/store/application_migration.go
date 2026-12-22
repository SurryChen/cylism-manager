package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

func (s *Store) GetApplicationMigration(id uint) (*model.ApplicationMigration, error) {
	var migration model.ApplicationMigration
	if err := s.db.First(&migration, id).Error; err != nil {
		return nil, err
	}
	return &migration, nil
}

func (s *Store) GetActiveApplicationMigration(applicationID uint) (*model.ApplicationMigration, error) {
	var migration model.ApplicationMigration
	err := s.db.Where("application_id = ? AND status = ?", applicationID, model.MigrationStatusActive).First(&migration).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &migration, err
}

func (s *Store) ListApplicationMigrations(applicationID uint) ([]model.ApplicationMigration, error) {
	var migrations []model.ApplicationMigration
	err := s.db.Where("application_id = ?", applicationID).Order("id DESC").Find(&migrations).Error
	return migrations, err
}

func (s *Store) CreateApplicationMigration(input model.ApplicationMigrationCreate) (*model.ApplicationMigration, error) {
	mode := input.Mode
	if mode == "" {
		mode = model.MigrationModeMaintenance
	}
	if mode != model.MigrationModeMaintenance && mode != model.MigrationModeParallel {
		return nil, fmt.Errorf("%w: 迁移模式无效", model.ErrApplicationMigrationTarget)
	}
	move := model.ApplicationNamespaceMove{
		ApplicationID:       input.ApplicationID,
		TargetEnvironmentID: input.TargetEnvironmentID, ReleaseID: input.ReleaseID, Mode: mode, OwnerID: input.OwnerID,
	}
	var task *model.ApplicationMigration
	err := s.db.Transaction(func(tx *gorm.DB) error {
		store := &Store{db: tx}
		app, err := store.GetApplication(input.ApplicationID)
		if err != nil {
			return err
		}
		move.SourceEnvironmentID = app.EnvironmentID
		_, target, err := store.checkApplicationNamespaceMove(move)
		if err != nil {
			return err
		}
		if app.EnvironmentID == target.ID {
			return model.ErrApplicationNamespaceMoveChanged
		}
		if err := ensureNoNamespaceMaintenance(tx, app.ID); err != nil {
			return err
		}
		var release model.Release
		if err := tx.First(&release, input.ReleaseID).Error; err != nil {
			return model.ErrApplicationNamespaceMoveChanged
		}
		version, image := input.Version, input.Image
		if version == "" {
			version = release.Version
		}
		if image == "" {
			image = release.Image
		}
		now := time.Now()
		task = &model.ApplicationMigration{
			ApplicationID: app.ID, ActiveApplicationID: &app.ID,
			SourceProjectID: app.ProjectID, SourceEnvironmentID: app.EnvironmentID, SourceClusterID: app.Environment.ClusterID, SourceNamespace: app.Environment.Namespace,
			TargetProjectID: target.ProjectID, TargetEnvironmentID: target.ID, TargetClusterID: target.ClusterID, TargetNamespace: target.Namespace,
			ReleaseID: release.ID, Version: version, Image: image, Mode: mode,
			Phase: model.NamespaceMovePreparing, Status: model.MigrationStatusActive, Revision: 1,
			Plan: input.Plan, Preflight: input.Preflight, SourceResources: input.SourceResources,
			OwnerID: input.OwnerID, StartedAt: &now,
		}
		return tx.Create(task).Error
	})
	if err != nil {
		return nil, err
	}
	return task, nil
}

// UpdateApplicationMigration advances the checkpoint or records an error while
// keeping the task active for retry. Revision CAS serializes all writers.
func (s *Store) UpdateApplicationMigration(task *model.ApplicationMigration, phase, detail string) error {
	result := s.db.Model(&model.ApplicationMigration{}).
		Where("id = ? AND status = ? AND revision = ?", task.ID, model.MigrationStatusActive, task.Revision).
		Updates(map[string]interface{}{"phase": phase, "detail": detail, "revision": task.Revision + 1})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return model.ErrApplicationMigrationConflict
	}
	task.Phase, task.Detail, task.Revision = phase, detail, task.Revision+1
	return nil
}

func (s *Store) CompleteApplicationMigration(task *model.ApplicationMigration, status, detail string) error {
	now := time.Now()
	result := s.db.Model(&model.ApplicationMigration{}).
		Where("id = ? AND application_id = ? AND status = ? AND revision = ?", task.ID, task.ApplicationID, model.MigrationStatusActive, task.Revision).
		Updates(map[string]interface{}{
			"status": status, "active_application_id": nil, "detail": detail, "completed_at": now, "revision": task.Revision + 1,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return model.ErrApplicationMigrationConflict
	}
	task.Status, task.ActiveApplicationID, task.Detail, task.CompletedAt, task.Revision = status, nil, detail, &now, task.Revision+1
	return nil
}

func (s *Store) UpdateApplicationMigrationCleanup(task *model.ApplicationMigration, status, detail string) error {
	result := s.db.Model(&model.ApplicationMigration{}).
		Where("id = ? AND status <> ? AND revision = ?", task.ID, model.MigrationStatusActive, task.Revision).
		Updates(map[string]interface{}{"cleanup_status": status, "cleanup_detail": detail, "revision": task.Revision + 1})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return model.ErrApplicationMigrationConflict
	}
	task.CleanupStatus, task.CleanupDetail, task.Revision = status, detail, task.Revision+1
	return nil
}

// AdoptApplicationMigration atomically commits the runtime project/environment
// change, moves exclusive managed domains, revokes integration sessions and
// completes the migration history record.
func (s *Store) AdoptApplicationMigration(migrationID, ownerID, expectedRevision uint) (*model.ApplicationMigration, error) {
	var result model.ApplicationMigration
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&result, migrationID).Error; err != nil {
			return err
		}
		if result.OwnerID != ownerID || result.Status != model.MigrationStatusActive || result.Phase != model.NamespaceMoveRouted ||
			(expectedRevision != 0 && result.Revision != expectedRevision) {
			return model.ErrApplicationMigrationConflict
		}
		store := &Store{db: tx}
		move := model.ApplicationNamespaceMove{
			ApplicationID: result.ApplicationID, SourceEnvironmentID: result.SourceEnvironmentID,
			TargetEnvironmentID: result.TargetEnvironmentID, ReleaseID: result.ReleaseID, OwnerID: ownerID, Mode: result.Mode,
		}
		app, target, err := store.checkApplicationNamespaceMove(move)
		if err != nil {
			return err
		}
		if app.EnvironmentID == target.ID {
			return model.ErrApplicationNamespaceMoveChanged
		}
		domains, err := store.planApplicationNamespaceMoveDomains(app, target)
		if err != nil {
			return err
		}
		update := tx.Model(&model.Application{}).
			Where("id = ? AND environment_id = ? AND project_id = ?", app.ID, result.SourceEnvironmentID, result.SourceProjectID).
			Updates(map[string]interface{}{"project_id": target.ProjectID, "environment_id": target.ID})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return model.ErrApplicationNamespaceMoveChanged
		}
		for _, id := range domains {
			domainUpdate := tx.Model(&model.ManagedDomain{}).Where("id = ? AND environment_id = ?", id, app.EnvironmentID).
				Updates(map[string]interface{}{"environment_id": target.ID, "namespace": target.Namespace})
			if domainUpdate.Error != nil {
				return domainUpdate.Error
			}
			if domainUpdate.RowsAffected != 1 {
				return model.ErrApplicationNamespaceMoveChanged
			}
		}
		now := time.Now()
		if err := tx.Model(&model.IntegrationSession{}).Where("application_id = ? AND revoked_at IS NULL", app.ID).Update("revoked_at", now).Error; err != nil {
			return err
		}
		completed := tx.Model(&model.ApplicationMigration{}).
			Where("id = ? AND status = ? AND phase = ? AND revision = ?", result.ID, model.MigrationStatusActive, model.NamespaceMoveRouted, result.Revision).
			Updates(map[string]interface{}{
				"status": model.MigrationStatusCompleted, "active_application_id": nil, "detail": "",
				"completed_at": now, "revision": result.Revision + 1,
			})
		if completed.Error != nil {
			return completed.Error
		}
		if completed.RowsAffected != 1 {
			return model.ErrApplicationMigrationConflict
		}
		result.Status, result.ActiveApplicationID, result.Detail, result.CompletedAt, result.Revision =
			model.MigrationStatusCompleted, nil, "", &now, result.Revision+1
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *Store) CancelApplicationMigration(task *model.ApplicationMigration) error {
	return s.CompleteApplicationMigration(task, model.MigrationStatusCanceled, task.Detail)
}

func ensureNoNamespaceMaintenance(tx *gorm.DB, applicationID uint) error {
	var active int64
	if err := tx.Model(&model.ApplicationMigration{}).
		Where("application_id = ? AND status = ?", applicationID, model.MigrationStatusActive).Count(&active).Error; err != nil {
		return err
	}
	if active != 0 {
		return model.ErrApplicationNamespaceMaintenanceActive
	}
	return nil
}

func ensureNoEnvironmentNamespaceMaintenance(tx *gorm.DB, environmentID uint) error {
	var active int64
	if err := tx.Model(&model.ApplicationMigration{}).
		Where("status = ? AND (source_environment_id = ? OR target_environment_id = ?)", model.MigrationStatusActive, environmentID, environmentID).
		Count(&active).Error; err != nil {
		return err
	}
	if active != 0 {
		return model.ErrApplicationNamespaceMaintenanceActive
	}
	return nil
}
