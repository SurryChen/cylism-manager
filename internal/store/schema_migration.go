package store

import (
	"fmt"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

// migrateLegacyApplicationState removes management-only ownership and imports
// active legacy migration checkpoints into the persistent migration history.
func migrateLegacyApplicationState(db *gorm.DB) error {
	if db.Migrator().HasTable("applications") && db.Migrator().HasColumn("applications", "management_project_id") {
		if err := db.Exec("UPDATE applications SET management_project_id = NULL WHERE management_project_id IS NOT NULL").Error; err != nil {
			return err
		}
		if err := db.Exec("DROP INDEX IF EXISTS idx_applications_management_project_id").Error; err != nil {
			return err
		}
		if err := db.Exec("ALTER TABLE applications DROP COLUMN management_project_id").Error; err != nil {
			return err
		}
	}
	if !db.Migrator().HasTable("application_namespace_maintenances") {
		return nil
	}
	type legacyRow struct {
		ID                  uint
		ApplicationID       uint
		SourceEnvironmentID uint
		TargetEnvironmentID uint
		ReleaseID           uint
		OwnerID             uint
		Parallel            bool
		Phase               string
		Plan                string
		Detail              string
		CreatedAt           time.Time
	}
	var rows []legacyRow
	if err := db.Table("application_namespace_maintenances").Order("id ASC").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		var app model.Application
		var source, target model.Environment
		if err := db.First(&app, row.ApplicationID).Error; err != nil {
			continue
		}
		if err := db.First(&source, row.SourceEnvironmentID).Error; err != nil {
			continue
		}
		if err := db.First(&target, row.TargetEnvironmentID).Error; err != nil {
			continue
		}
		var release model.Release
		_ = db.First(&release, row.ReleaseID).Error
		mode := model.MigrationModeMaintenance
		if row.Parallel {
			mode = model.MigrationModeParallel
		}
		active := app.ID
		created := row.CreatedAt
		if created.IsZero() {
			created = time.Now()
		}
		started := created
		migration := model.ApplicationMigration{
			ID: row.ID, ApplicationID: app.ID, ActiveApplicationID: &active,
			SourceProjectID: source.ProjectID, SourceEnvironmentID: source.ID, SourceClusterID: source.ClusterID, SourceNamespace: source.Namespace,
			TargetProjectID: target.ProjectID, TargetEnvironmentID: target.ID, TargetClusterID: target.ClusterID, TargetNamespace: target.Namespace,
			ReleaseID: row.ReleaseID, Version: release.Version, Image: release.Image, Mode: mode,
			Phase: row.Phase, Status: model.MigrationStatusActive, Revision: 1, Plan: row.Plan, Detail: row.Detail,
			OwnerID: row.OwnerID, StartedAt: &started, CreatedAt: created, UpdatedAt: created,
		}
		if migration.Phase == "" {
			migration.Phase = model.NamespaceMovePreparing
		}
		if err := db.Create(&migration).Error; err != nil {
			// A second active checkpoint for the same app cannot be represented.
			if !isUniqueConstraintError(err) {
				return fmt.Errorf("导入旧迁移检查点 %d: %w", row.ID, err)
			}
		}
	}
	return db.Exec("DROP TABLE application_namespace_maintenances").Error
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return containsAny(text, "UNIQUE constraint failed", "constraint failed: UNIQUE", "Duplicate entry")
}

func containsAny(value string, parts ...string) bool {
	for _, part := range parts {
		if len(part) > 0 && len(value) >= len(part) && indexOf(value, part) >= 0 {
			return true
		}
	}
	return false
}

func indexOf(value, part string) int {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return i
		}
	}
	return -1
}
