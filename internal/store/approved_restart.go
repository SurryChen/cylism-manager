package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

func (s *Store) FindApprovedRestart(ctx context.Context, operation model.ApprovedRestart) (*model.Release, error) {
	return findApprovedRestart(s.db.WithContext(ctx), operation)
}

func findApprovedRestart(db *gorm.DB, operation model.ApprovedRestart) (*model.Release, error) {
	var release model.Release
	result := db.Where("ai_operation_key = ?", operation.OperationKey).Limit(1).Find(&release)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if release.AIApprovalDigest != operation.RequestDigest {
		return nil, model.ErrApprovedRestartConflict
	}
	return &release, nil
}

func (s *Store) CreateApprovedRestart(ctx context.Context, release *model.Release, operation model.ApprovedRestart) (bool, error) {
	created := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Take the SQLite writer lock before reading the authorization and target.
		// This serializes the check with settings edits, template edits and release creation.
		lock := tx.Exec("UPDATE system_configs SET value = value WHERE key = ?", aiToolSettingsKey)
		if lock.Error != nil {
			return lock.Error
		}
		var settings model.SystemConfig
		if err := tx.Where("key = ?", aiToolSettingsKey).Take(&settings).Error; err != nil {
			return err
		}
		if model.ApprovalDigest(settings.Value) != operation.SettingsDigest {
			return model.ErrApprovedRestartStale
		}
		existing, err := findApprovedRestart(tx, operation)
		if err == nil {
			*release = *existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := ensureNoNamespaceMaintenance(tx, release.ApplicationID); err != nil {
			return err
		}
		var app model.Application
		if err := tx.Preload("Environment").First(&app, release.ApplicationID).Error; err != nil {
			return err
		}
		if app.DefaultDeploymentTemplateID == nil || app.EnvironmentID != release.ExpectedEnvironmentID {
			return model.ErrApprovedRestartStale
		}
		var template model.ApplicationDeploymentTemplate
		if err := tx.Where("application_id = ? AND enabled = ?", app.ID, true).First(&template, *app.DefaultDeploymentTemplateID).Error; err != nil {
			return err
		}
		var latest model.Release
		if err := tx.Where("application_id = ?", app.ID).Order("sequence desc").Take(&latest).Error; err != nil {
			return err
		}
		if latest.Status != model.ReleaseStatusSucceeded || model.RestartBinding(&app, &template, &latest, operation.SettingsDigest) != operation.PreviewBinding ||
			release.Sequence != latest.Sequence+1 {
			return model.ErrApprovedRestartStale
		}
		var active int64
		if err := tx.Model(&model.Release{}).Where("application_id = ? AND status NOT IN ?", app.ID,
			[]string{model.ReleaseStatusSucceeded, model.ReleaseStatusFailed, model.ReleaseStatusRolledBack}).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return model.ErrApprovedRestartStale
		}
		audit, err := json.Marshal(map[string]string{
			"source": operation.Source, "operation_id": operation.OperationID,
			"run_id": operation.RunID, "approver": operation.Approver, "preview_binding": operation.PreviewBinding,
		})
		if err != nil {
			return err
		}
		release.AIOperationKey = &operation.OperationKey
		release.AIApprovalDigest = operation.RequestDigest
		release.AIApprovalAudit = string(audit)
		release.TemplateID, release.TemplateRevision = &template.ID, template.Revision
		release.SourceReleaseID = &latest.ID
		if err := tx.Create(release).Error; err != nil {
			return err
		}
		created = true
		return nil
	})
	return created, err
}
