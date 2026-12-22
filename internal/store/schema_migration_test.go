package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
)

func TestLegacyApplicationOwnershipAndMaintenanceImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	first, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	source := model.Project{Name: "源", OwnerID: 1}
	target := model.Project{Name: "目标", OwnerID: 1}
	for _, project := range []*model.Project{&source, &target} {
		if err := first.CreateProject(project); err != nil {
			t.Fatal(err)
		}
	}
	origin := model.Environment{ProjectID: source.ID, ClusterID: 7, Name: "testing", Namespace: "source-testing"}
	destination := model.Environment{ProjectID: target.ID, ClusterID: 7, Name: "testing", Namespace: "target-testing"}
	for _, env := range []*model.Environment{&origin, &destination} {
		if err := first.CreateEnvironment(env); err != nil {
			t.Fatal(err)
		}
	}
	app, release := seedMigrationApp(t, first, source.ID, origin.ID, "account")
	if err := first.DB().Exec("ALTER TABLE applications ADD COLUMN management_project_id integer").Error; err != nil {
		t.Fatal(err)
	}
	if err := first.DB().Exec("UPDATE applications SET management_project_id = ? WHERE id = ?", target.ID, app.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := first.DB().Exec(`CREATE TABLE application_namespace_maintenances (
		id integer primary key, application_id integer, source_environment_id integer, target_environment_id integer,
		release_id integer, owner_id integer, parallel numeric, phase text, plan text, detail text, created_at datetime, updated_at datetime
	)`).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := first.DB().Exec(`INSERT INTO application_namespace_maintenances
		(id, application_id, source_environment_id, target_environment_id, release_id, owner_id, parallel, phase, plan, detail, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		42, app.ID, origin.ID, destination.ID, release.ID, 1, 1, model.NamespaceMovePrepared, "{}", "", now, now).Error; err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := first.DB().DB(); err == nil {
		_ = sqlDB.Close()
	}
	second, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if second.DB().Migrator().HasColumn("applications", "management_project_id") {
		t.Fatal("legacy management_project_id column should be removed")
	}
	if second.DB().Migrator().HasTable("application_namespace_maintenances") {
		t.Fatal("legacy maintenance table should be removed after import")
	}
	migration, err := second.GetApplicationMigration(42)
	if err != nil {
		t.Fatal(err)
	}
	if migration.ApplicationID != app.ID || migration.Mode != model.MigrationModeParallel || migration.Status != model.MigrationStatusActive ||
		migration.SourceProjectID != source.ID || migration.TargetProjectID != target.ID || migration.Phase != model.NamespaceMovePrepared {
		t.Fatalf("imported migration: %+v", migration)
	}
}
