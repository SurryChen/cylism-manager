package store

import (
	"testing"

	"github.com/cylism/cylism-manager/internal/model"
)

func TestDatabaseBindingUpgradeReplacesTemplateOnlyUniqueIndex(t *testing.T) {
	path := t.TempDir() + "/manager.db"
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	db := s.DB()
	if err := db.Exec("CREATE UNIQUE INDEX idx_database_bindings_template_id ON database_bindings(template_id)").Error; err != nil {
		t.Fatal(err)
	}
	legacy := model.DatabaseBinding{TemplateID: 1, ApplicationID: 2, InstanceID: 3, Prefix: "DATABASE", Username: "existing"}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	second := model.DatabaseBinding{TemplateID: 1, ApplicationID: 2, InstanceID: 3, Prefix: "GAME_DB_READ"}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	bindings, err := s.ListDatabaseBindingsForTemplate(1)
	if err != nil || len(bindings) != 2 || bindings[0].ID != legacy.ID || bindings[0].Username != "existing" || bindings[0].Role != model.DatabaseBindingPrimary {
		t.Fatalf("template bindings after upgrade: %+v, %v", bindings, err)
	}
	second.ID = 0
	second.Prefix, second.Role = "ANOTHER_PRIMARY", model.DatabaseBindingPrimary
	if err := db.Create(&second).Error; err == nil {
		t.Fatal("a second primary binding was accepted")
	}
	second.ID = 0
	second.Prefix, second.Role = "GAME_DB_READ", model.DatabaseBindingAdditional
	if err := db.Create(&second).Error; err == nil {
		t.Fatal("duplicate prefix was accepted")
	}
}

func TestDatabaseBindingRoleUpgradePrefersSavedMigrationAndPreservesAdditionalOnlyTemplates(t *testing.T) {
	s, err := New(t.TempDir() + "/manager.db")
	if err != nil {
		t.Fatal(err)
	}
	db := s.DB()
	template := model.ApplicationDeploymentTemplate{ApplicationID: 1, Name: "test", Spec: `{"migration":{"enabled":true,"database_prefix":"APP_DB"}}`}
	if err := db.Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	for _, binding := range []model.DatabaseBinding{
		{TemplateID: template.ID, ApplicationID: 1, InstanceID: 1, Prefix: "DATABASE", AccessMode: "legacy"},
		{TemplateID: template.ID, ApplicationID: 1, InstanceID: 1, Prefix: "APP_DB", AccessMode: "read_write", MigrationUsername: "ddl"},
		{TemplateID: template.ID + 1, ApplicationID: 1, InstanceID: 1, Prefix: "DATA", Role: model.DatabaseBindingAdditional, AccessMode: "read_only"},
	} {
		if err := db.Create(&binding).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateDatabaseBindingRoles(db); err != nil {
		t.Fatal(err)
	}
	if err := migrateDatabaseBindingRoles(db); err != nil {
		t.Fatal(err)
	}
	bindings, err := s.ListDatabaseBindingsForTemplate(template.ID)
	if err != nil || len(bindings) != 2 || bindings[0].Role != model.DatabaseBindingPrimary || bindings[0].Prefix != "APP_DB" || bindings[1].Role != model.DatabaseBindingAdditional {
		t.Fatalf("unexpected migrated bindings: %+v, %v", bindings, err)
	}
	other, err := s.ListDatabaseBindingsForTemplate(template.ID + 1)
	if err != nil || len(other) != 1 || other[0].Role != model.DatabaseBindingAdditional {
		t.Fatalf("unexpected additional-only bindings: %+v, %v", other, err)
	}
}
