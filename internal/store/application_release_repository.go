package store

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RecoverInterruptedMigrationReleases never replays SQL after a manager restart.
// Kubernetes still owns the bounded Job; an explicit retry rechecks its ledger.
func (s *Store) RecoverInterruptedMigrationReleases() error {
	var releases []model.Release
	if err := s.db.Where("status IN ?", []string{model.ReleaseStatusDraft, model.ReleaseStatusValidating, model.ReleaseStatusMigrating, model.ReleaseStatusApplying, model.ReleaseStatusWaitingReady}).Find(&releases).Error; err != nil {
		return err
	}
	for _, release := range releases {
		var spec struct{ Migration *struct{ Enabled bool } }
		if json.Unmarshal([]byte(release.DesiredSpec), &spec) != nil || spec.Migration == nil || !spec.Migration.Enabled {
			continue
		}
		now := time.Now()
		detail := "平台重启导致发布中断，未自动重放 SQL。请先核实迁移 Job 和数据库状态，再显式重试；未完成的迁移会阻止后续发布。"
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&model.Release{}).Where("id = ?", release.ID).Updates(map[string]interface{}{"status": model.ReleaseStatusFailed, "completed_at": now}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.ReleaseOperation{}).Where("release_id = ? AND status = ?", release.ID, model.ReleaseOperationRunning).Updates(map[string]interface{}{"status": model.ReleaseOperationFailed, "completed_at": now, "detail": detail}).Error; err != nil {
				return err
			}
			if err := tx.Create(&model.ReleaseOperation{ReleaseID: release.ID, Step: "interrupted", Status: model.ReleaseOperationFailed, Detail: detail, StartedAt: &now, CompletedAt: &now}).Error; err != nil {
				return err
			}
			return tx.Create(&model.OperationLog{ResourceType: "release", ResourceID: release.ID, Step: "interrupted", Status: model.ReleaseOperationFailed, Detail: detail, CreatedAt: now}).Error
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateRelease(release *model.Release) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := ensureNoNamespaceMaintenance(tx, release.ApplicationID); err != nil {
			return err
		}
		var app model.Application
		appErr := tx.Select("id", "project_id", "environment_id").First(&app, release.ApplicationID).Error
		if appErr != nil && !errors.Is(appErr, gorm.ErrRecordNotFound) {
			return appErr
		}
		if appErr == nil {
			if err := ensureProjectNotArchived(tx, app.ProjectID); err != nil {
				return err
			}
			if release.ExpectedEnvironmentID != 0 {
				if app.EnvironmentID != release.ExpectedEnvironmentID {
					return model.ErrApplicationNamespaceMoveChanged
				}
			}
		}
		if err := tx.Create(release).Error; err != nil {
			return err
		}
		if appErr == nil {
			if err := tx.Model(&model.Application{}).Where("id = ?", release.ApplicationID).Update("uninstalled_at", nil).Error; err != nil {
				return err
			}
		}
		if release.ProductVersionID == 0 {
			return nil
		}
		var count int64
		if err := tx.Raw(`
			SELECT COUNT(*)
			FROM product_versions pv
			JOIN products p ON p.id = pv.product_id
			JOIN applications a ON a.id = ?
			JOIN projects owner_project ON owner_project.id = a.project_id
			WHERE pv.id = ? AND pv.name = ? AND p.owner_id = owner_project.owner_id
			AND (
				p.project_id = a.project_id
				OR EXISTS (SELECT 1 FROM product_projects pp WHERE pp.product_id = p.id AND pp.project_id = a.project_id)
				OR EXISTS (SELECT 1 FROM product_applications pa WHERE pa.product_id = p.id AND pa.application_id = a.id)
			)`, release.ApplicationID, release.ProductVersionID, release.Version).Scan(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return model.ErrProductResourceAccess
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.ProductVersionDeployment{VersionID: release.ProductVersionID, ReleaseID: release.ID}).Error; err != nil {
			return err
		}
		return tx.Model(&model.ProductVersion{}).Where("id = ?", release.ProductVersionID).UpdateColumn("revision", gorm.Expr("revision + 1")).Error
	})
}

func (s *Store) UpdateApplication(application *model.Application) error {
	if err := application.SetCapabilities(application.Capabilities); err != nil {
		return err
	}
	return s.db.Omit("ProjectID", "EnvironmentID", "IngressEnvironmentID", "IngressNamespace").Save(application).Error
}

func (s *Store) CreateApplicationManagedFile(file *model.ApplicationManagedFile) error {
	if file.Version == 0 {
		file.Version = 1
	}
	if file.Format == "" {
		file.Format = "text"
	}
	return s.db.Create(file).Error
}

func (s *Store) ListApplicationManagedFiles(applicationID uint) ([]model.ApplicationManagedFile, error) {
	var files []model.ApplicationManagedFile
	err := s.db.Where("application_id = ? AND enabled = ?", applicationID, true).Order("id asc").Find(&files).Error
	return files, err
}

func (s *Store) GetApplicationManagedFile(applicationID, fileID uint) (*model.ApplicationManagedFile, error) {
	var file model.ApplicationManagedFile
	err := s.db.Where("application_id = ? AND id = ? AND enabled = ?", applicationID, fileID, true).First(&file).Error
	return &file, err
}

func (s *Store) UpsertApplicationManagedFile(file *model.ApplicationManagedFile) error {
	var existing model.ApplicationManagedFile
	err := s.db.Where("application_id = ? AND resource_kind = ? AND resource_name = ? AND key = ?", file.ApplicationID, file.ResourceKind, file.ResourceName, file.Key).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.CreateApplicationManagedFile(file)
	}
	if err != nil {
		return err
	}
	file.ID = existing.ID
	file.Version = existing.Version
	file.CreatedAt = existing.CreatedAt
	return s.db.Model(&existing).Updates(map[string]interface{}{"mount_path": file.MountPath, "format": file.Format, "enabled": file.Enabled}).Error
}

// DisableApplicationManagedFilesNotIn disables bindings that are no longer
// present in the published template. The row is retained so a later re-enable
// keeps its optimistic version history.
func (s *Store) DisableApplicationManagedFilesNotIn(applicationID uint, bindings map[string]struct{}) error {
	files, err := s.ListApplicationManagedFiles(applicationID)
	if err != nil {
		return err
	}
	for _, file := range files {
		if _, keep := bindings[file.BindingKey()]; keep {
			continue
		}
		if err := s.db.Model(&model.ApplicationManagedFile{}).Where("id = ?", file.ID).Update("enabled", false).Error; err != nil {
			return err
		}
	}
	return nil
}

// AdvanceApplicationManagedFileVersion is optimistic concurrency protection
// for a resource mutation that has already succeeded in Kubernetes.
func (s *Store) AdvanceApplicationManagedFileVersion(applicationID, fileID, expected uint) (uint, error) {
	result := s.db.Model(&model.ApplicationManagedFile{}).
		Where("application_id = ? AND id = ? AND version = ? AND enabled = ?", applicationID, fileID, expected, true).
		Update("version", expected+1)
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected != 1 {
		return 0, gorm.ErrRecordNotFound
	}
	return expected + 1, nil
}

// ReplaceApplicationCapabilities atomically replaces opaque application-level
// metadata without changing its templates or release history.
func (s *Store) ReplaceApplicationCapabilities(applicationID uint, values []string) (*model.Application, error) {
	capabilityHolder := &model.Application{}
	if err := capabilityHolder.SetCapabilities(values); err != nil {
		return nil, err
	}
	if err := s.db.Model(&model.Application{}).Where("id = ?", applicationID).Update("capabilities", capabilityHolder.CapabilitiesData).Error; err != nil {
		return nil, err
	}
	return s.GetApplication(applicationID)
}

func (s *Store) GetRelease(id uint) (*model.Release, error) {
	var release model.Release
	err := s.db.Preload("Operations").First(&release, id).Error
	return &release, err
}

func (s *Store) ListReleases(applicationID uint) ([]model.Release, error) {
	var releases []model.Release
	err := s.db.Where("application_id = ?", applicationID).Order("sequence desc").Find(&releases).Error
	return releases, err
}

// ListReleasesByApplications loads release history for a workspace in one
// query. The workspace view otherwise turns this into one query per app.
func (s *Store) ListReleasesByApplications(applicationIDs []uint) (map[uint][]model.Release, error) {
	result := make(map[uint][]model.Release, len(applicationIDs))
	if len(applicationIDs) == 0 {
		return result, nil
	}
	var releases []model.Release
	if err := s.db.Where("application_id IN ?", applicationIDs).Order("sequence desc").Find(&releases).Error; err != nil {
		return nil, err
	}
	for _, release := range releases {
		result[release.ApplicationID] = append(result[release.ApplicationID], release)
	}
	return result, nil
}

func (s *Store) UpdateRelease(release *model.Release) error {
	return s.db.Save(release).Error
}

func (s *Store) GetLatestSuccessfulRelease(applicationID uint) (*model.Release, error) {
	var release model.Release
	err := s.db.Where("application_id = ? AND status = ?", applicationID, model.ReleaseStatusSucceeded).
		Order("sequence desc").First(&release).Error
	return &release, err
}

func (s *Store) CreateReleaseOperation(operation *model.ReleaseOperation) error {
	return s.db.Create(operation).Error
}

func (s *Store) UpdateReleaseOperation(operation *model.ReleaseOperation) error {
	return s.db.Save(operation).Error
}

func (s *Store) ListReleaseOperations(releaseID uint) ([]model.ReleaseOperation, error) {
	var operations []model.ReleaseOperation
	err := s.db.Where("release_id = ?", releaseID).Order("created_at asc").Find(&operations).Error
	return operations, err
}

// ListReleasesPage returns a stable page across the explicitly authorized applications.
func (s *Store) ListReleasesPage(applicationIDs []uint, limit, offset int) ([]model.Release, int64, error) {
	items := []model.Release{}
	query := s.db.Model(&model.Release{}).Where("application_id IN ?", applicationIDs)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Order("created_at desc, id desc").Limit(limit).Offset(offset).Find(&items).Error
	return items, total, err
}
