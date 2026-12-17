package applicationapi

import (
	"strings"
	"testing"

	"github.com/cylism/cylism-manager/internal/model"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
)

func TestValidateBoundDatabaseTemplate(t *testing.T) {
	current := &model.ApplicationDeploymentTemplate{Spec: `{"config":{"DATABASE_HOST":"mysql.internal","DATABASE_PORT":"3306","DATABASE_NAME":"app_db","DATABASE_USER":"app_user"},"secrets":{"DATABASE_PASSWORD":""}}`}
	valid := func() applicationservice.ReleaseSpec {
		return applicationservice.ReleaseSpec{
			Config:  map[string]string{"DATABASE_HOST": "mysql.internal", "DATABASE_PORT": "3306", "DATABASE_NAME": "app_db", "DATABASE_USER": "app_user", "LOG_LEVEL": "debug"},
			Secrets: map[string]string{"DATABASE_PASSWORD": ""},
		}
	}
	if err := validateBoundDatabaseTemplate(current, valid(), model.DatabaseBinding{Prefix: "DATABASE"}); err != nil {
		t.Fatalf("unrelated template edit rejected: %v", err)
	}
	changedHost := valid()
	changedHost.Config["DATABASE_HOST"] = "other.internal"
	if err := validateBoundDatabaseTemplate(current, changedHost, model.DatabaseBinding{Prefix: "DATABASE"}); err == nil || !strings.Contains(err.Error(), "DATABASE_HOST") {
		t.Fatalf("changed database host accepted: %v", err)
	}
	removedPassword := valid()
	delete(removedPassword.Secrets, "DATABASE_PASSWORD")
	if err := validateBoundDatabaseTemplate(current, removedPassword, model.DatabaseBinding{Prefix: "DATABASE"}); err == nil {
		t.Fatal("removed database password accepted")
	}
	changedPassword := valid()
	changedPassword.Secrets["DATABASE_PASSWORD"] = "new-password"
	if err := validateBoundDatabaseTemplate(current, changedPassword, model.DatabaseBinding{Prefix: "DATABASE"}); err == nil {
		t.Fatal("replaced database password accepted")
	}
	fileConfig := valid()
	fileConfig.ConfigFileKeys = []string{"DATABASE_HOST"}
	if err := validateBoundDatabaseTemplate(current, fileConfig, model.DatabaseBinding{Prefix: "DATABASE"}); err == nil {
		t.Fatal("file-only database host accepted")
	}
	fileSecret := valid()
	fileSecret.SecretFileKeys = []string{"DATABASE_PASSWORD"}
	if err := validateBoundDatabaseTemplate(current, fileSecret, model.DatabaseBinding{Prefix: "DATABASE"}); err == nil {
		t.Fatal("file-only database password accepted")
	}
	disabled := valid()
	disabled.ConfigDisabled = []string{"DATABASE_HOST"}
	if err := validateBoundDatabaseTemplate(current, disabled, model.DatabaseBinding{Prefix: "DATABASE"}); err == nil {
		t.Fatal("disabled database host accepted")
	}
}

func TestTemplateMigrationUsesOnlyTheStructureBinding(t *testing.T) {
	current := &model.ApplicationDeploymentTemplate{Spec: `{}`}
	bindings := []model.DatabaseBinding{
		{ID: 1, Prefix: "GAME_DB_READ", Role: model.DatabaseBindingAdditional, AccessMode: "read_only"},
		{ID: 2, Prefix: "DATABASE", Role: model.DatabaseBindingPrimary, AccessMode: "read_write", MigrationUsername: "app_schema"},
	}
	spec := applicationservice.ReleaseSpec{
		Secrets:   map[string]string{"DATABASE_PASSWORD": "", "GAME_DB_READ_PASSWORD": ""},
		Migration: &applicationservice.MigrationSpec{Enabled: true},
	}
	if err := validateBoundDatabaseTemplates(current, spec, bindings); err != nil {
		t.Fatal(err)
	}
	if spec.Migration.DatabaseBindingID != 2 || spec.Migration.DatabasePrefix != "DATABASE" {
		t.Fatal("migration did not resolve to the dedicated binding")
	}
	spec.Migration.DatabasePrefix = "GAME_DB_READ"
	if err := validateBoundDatabaseTemplates(current, spec, bindings); err == nil {
		t.Fatal("a runtime-only binding was accepted for schema changes")
	}
	bindings[1].MigrationUsername = ""
	bindings[1].AccessMode = "legacy"
	spec.Migration.DatabasePrefix = ""
	if err := validateBoundDatabaseTemplates(current, spec, bindings); err != nil {
		t.Fatalf("original primary account cannot be used: %v", err)
	}
}
