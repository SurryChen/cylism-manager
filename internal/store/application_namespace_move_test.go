package store

import (
	"errors"
	"testing"

	"github.com/cylism/cylism-manager/internal/model"
)

func seedMigrationApp(t *testing.T, s *Store, sourceProjectID uint, sourceEnvID uint, name string) (*model.Application, *model.Release) {
	t.Helper()
	app := model.Application{Name: name, ProjectID: sourceProjectID, EnvironmentID: sourceEnvID}
	if err := s.CreateApplication(&app); err != nil {
		t.Fatal(err)
	}
	release := model.Release{ApplicationID: app.ID, Sequence: 1, Version: "v1", Image: "registry/app:v1", Status: model.ReleaseStatusSucceeded}
	if err := s.CreateRelease(&release); err != nil {
		t.Fatal(err)
	}
	return &app, &release
}

func TestCrossProjectMigrationLifecycle(t *testing.T) {
	s := setupTestDB(t)
	source := model.Project{Name: "源项目", OwnerID: 1}
	target := model.Project{Name: "目标项目", OwnerID: 1}
	for _, project := range []*model.Project{&source, &target} {
		if err := s.CreateProject(project); err != nil {
			t.Fatal(err)
		}
	}
	origin := model.Environment{ProjectID: source.ID, ClusterID: 7, Name: "testing", Namespace: "project-source-testing"}
	destination := model.Environment{ProjectID: target.ID, ClusterID: 7, Name: "testing", Namespace: "project-target-testing"}
	for _, env := range []*model.Environment{&origin, &destination} {
		if err := s.CreateEnvironment(env); err != nil {
			t.Fatal(err)
		}
	}
	app, release := seedMigrationApp(t, s, source.ID, origin.ID, "account")
	domain := model.ManagedDomain{Hostname: "account.example.com", Namespace: origin.Namespace, EnvironmentID: origin.ID}
	if err := s.DB().Create(&domain).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.CreateApplicationEndpoint(&model.ApplicationEndpoint{ApplicationID: app.ID, DomainID: domain.ID, Domain: domain.Hostname, ServicePort: 80}); err != nil {
		t.Fatal(err)
	}
	move := model.ApplicationNamespaceMove{ApplicationID: app.ID, SourceEnvironmentID: origin.ID, TargetEnvironmentID: destination.ID, ReleaseID: release.ID, OwnerID: 1}
	if err := s.CheckApplicationNamespaceMove(move); err != nil {
		t.Fatalf("cross-project target should be accepted without management transfer: %v", err)
	}
	domains, err := s.PlanApplicationNamespaceMoveDomains(move)
	if err != nil || len(domains) != 1 || domains[0] != domain.ID {
		t.Fatalf("exclusive domain plan: %v, %v", domains, err)
	}
	task, err := s.CreateApplicationMigration(model.ApplicationMigrationCreate{
		ApplicationID: app.ID, OwnerID: 1, TargetEnvironmentID: destination.ID, ReleaseID: release.ID,
		Mode: model.MigrationModeMaintenance, Plan: "{}",
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.ActiveApplicationID == nil || task.SourceProjectID != source.ID || task.TargetProjectID != target.ID || task.Phase != model.NamespaceMovePreparing {
		t.Fatalf("created migration: %+v", task)
	}
	if _, err := s.CreateApplicationMigration(model.ApplicationMigrationCreate{
		ApplicationID: app.ID, OwnerID: 1, TargetEnvironmentID: destination.ID, ReleaseID: release.ID, Mode: model.MigrationModeMaintenance,
	}); !errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive) {
		t.Fatalf("accepted a concurrent migration: %v", err)
	}
	if err := s.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 2, ExpectedEnvironmentID: origin.ID}); !errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive) {
		t.Fatalf("accepted a release during migration: %v", err)
	}
	if err := s.DeleteEnvironment(destination.ID); !errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive) {
		t.Fatalf("accepted deletion of the target environment: %v", err)
	}
	if _, err := s.AdoptApplicationMigration(task.ID, 1, task.Revision); !errors.Is(err, model.ErrApplicationMigrationConflict) {
		t.Fatalf("adopted before routed: %v", err)
	}
	if err := s.UpdateApplicationMigration(task, model.NamespaceMovePrepared, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateApplicationMigration(task, model.NamespaceMoveRouted, ""); err != nil {
		t.Fatal(err)
	}
	adopted, err := s.AdoptApplicationMigration(task.ID, 1, task.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if adopted.Status != model.MigrationStatusCompleted || adopted.ActiveApplicationID != nil {
		t.Fatalf("completed migration: %+v", adopted)
	}
	got, err := s.GetApplication(app.ID)
	if err != nil || got.ProjectID != target.ID || got.EnvironmentID != destination.ID {
		t.Fatalf("runtime project/environment after adopt: %+v, %v", got, err)
	}
	binding, err := s.GetManagedDomain(domain.ID)
	if err != nil || binding.EnvironmentID != destination.ID || binding.Namespace != destination.Namespace {
		t.Fatalf("domain binding after adopt: %+v, %v", binding, err)
	}
	if active, err := s.GetActiveApplicationMigration(app.ID); err != nil || active != nil {
		t.Fatalf("active migration after adopt: %+v, %v", active, err)
	}
	history, err := s.ListApplicationMigrations(app.ID)
	if err != nil || len(history) != 1 || history[0].ID != task.ID || history[0].Status != model.MigrationStatusCompleted {
		t.Fatalf("migration history: %+v, %v", history, err)
	}
	if err := s.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 2, ExpectedEnvironmentID: origin.ID}); !errors.Is(err, model.ErrApplicationNamespaceMoveChanged) {
		t.Fatalf("accepted release against old namespace: %v", err)
	}
	if err := s.UpdateApplicationMigrationCleanup(adopted, model.MigrationCleanupDone, ""); err != nil {
		t.Fatalf("record cleanup: %v", err)
	}
}

func TestParallelMigrationReservesTargetApplicationName(t *testing.T) {
	s := setupTestDB(t)
	project := model.Project{Name: "项目", OwnerID: 1}
	if err := s.CreateProject(&project); err != nil {
		t.Fatal(err)
	}
	source := model.Environment{ProjectID: project.ID, ClusterID: 7, Name: "testing", Namespace: "project-testing"}
	target := model.Environment{ProjectID: project.ID, ClusterID: 7, Name: "production", Namespace: "project-production"}
	for _, env := range []*model.Environment{&source, &target} {
		if err := s.CreateEnvironment(env); err != nil {
			t.Fatal(err)
		}
	}
	app, release := seedMigrationApp(t, s, project.ID, source.ID, "account")
	task, err := s.CreateApplicationMigration(model.ApplicationMigrationCreate{
		ApplicationID: app.ID, OwnerID: 1, TargetEnvironmentID: target.ID, ReleaseID: release.ID, Mode: model.MigrationModeParallel,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateApplication(&model.Application{Name: app.Name, ProjectID: project.ID, EnvironmentID: target.ID}); !errors.Is(err, model.ErrApplicationNamespaceMaintenanceActive) {
		t.Fatalf("target reservation did not block a same-name application: %v", err)
	}
	if err := s.CompleteApplicationMigration(task, model.MigrationStatusCanceled, "已取消迁移"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateApplication(&model.Application{Name: app.Name, ProjectID: project.ID, EnvironmentID: target.ID}); err != nil {
		t.Fatalf("cancelled migration should release reservation: %v", err)
	}
}

func TestSharedDomainBlocksMigrationPlan(t *testing.T) {
	s := setupTestDB(t)
	project := model.Project{Name: "项目", OwnerID: 1}
	if err := s.CreateProject(&project); err != nil {
		t.Fatal(err)
	}
	source := model.Environment{ProjectID: project.ID, ClusterID: 7, Name: "testing", Namespace: "project-testing"}
	target := model.Environment{ProjectID: project.ID, ClusterID: 7, Name: "production", Namespace: "project-production"}
	for _, env := range []*model.Environment{&source, &target} {
		if err := s.CreateEnvironment(env); err != nil {
			t.Fatal(err)
		}
	}
	app, release := seedMigrationApp(t, s, project.ID, source.ID, "account")
	other, _ := seedMigrationApp(t, s, project.ID, source.ID, "other")
	domain := model.ManagedDomain{Hostname: "shared.example.com", Namespace: source.Namespace, EnvironmentID: source.ID}
	if err := s.DB().Create(&domain).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint{app.ID, other.ID} {
		if err := s.CreateApplicationEndpoint(&model.ApplicationEndpoint{ApplicationID: id, DomainID: domain.ID, Domain: domain.Hostname, ServicePort: 80}); err != nil {
			t.Fatal(err)
		}
	}
	move := model.ApplicationNamespaceMove{ApplicationID: app.ID, SourceEnvironmentID: source.ID, TargetEnvironmentID: target.ID, ReleaseID: release.ID, OwnerID: 1}
	if _, err := s.PlanApplicationNamespaceMoveDomains(move); err == nil {
		t.Fatal("shared domain should block migration")
	}
}
