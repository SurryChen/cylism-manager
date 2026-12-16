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
	if err != nil || len(bindings) != 2 || bindings[0].ID != legacy.ID || bindings[0].Username != "existing" {
		t.Fatalf("template bindings after upgrade: %+v, %v", bindings, err)
	}
	second.ID = 0
	if err := db.Create(&second).Error; err == nil {
		t.Fatal("duplicate prefix was accepted")
	}
}
