package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
)

func seedApplicationLifecycle(t *testing.T, s *Store) (*model.Project, *model.Environment, *model.Application) {
	t.Helper()
	project := &model.Project{Name: "grafana", Slug: "grafana", OwnerID: 1}
	if err := s.CreateProject(project); err != nil {
		t.Fatal(err)
	}
	environment := &model.Environment{ProjectID: project.ID, ClusterID: 7, Name: "production", Namespace: "project-grafana-production"}
	if err := s.CreateEnvironment(environment); err != nil {
		t.Fatal(err)
	}
	app := &model.Application{ProjectID: project.ID, EnvironmentID: environment.ID, Name: "grafana", WorkloadKind: "deployment", CreatedBy: 1}
	if err := s.CreateApplication(app); err != nil {
		t.Fatal(err)
	}
	return project, environment, app
}

func TestApplicationUninstallStateClearsOnNewRelease(t *testing.T) {
	st, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	_, _, app := seedApplicationLifecycle(t, st)
	if err := st.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 1, Image: "grafana:1", DesiredSpec: "{}", Status: model.ReleaseStatusSucceeded, CreatedBy: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkApplicationUninstalled(app.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	stored, err := st.GetApplication(app.ID)
	if err != nil || stored.UninstalledAt == nil {
		t.Fatalf("uninstall timestamp missing: %#v err=%v", stored, err)
	}
	if err := st.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 2, Image: "grafana:2", DesiredSpec: "{}", Status: model.ReleaseStatusDraft, CreatedBy: 1}); err != nil {
		t.Fatal(err)
	}
	stored, err = st.GetApplication(app.ID)
	if err != nil || stored.UninstalledAt != nil {
		t.Fatalf("redeploy release must clear uninstall timestamp: %#v err=%v", stored, err)
	}
}

func TestApplicationUninstallBlocksActiveReleaseAndDatabaseTask(t *testing.T) {
	st, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	_, _, app := seedApplicationLifecycle(t, st)
	template := &model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "default", Enabled: true, Spec: "{}"}
	if err := st.CreateApplicationDeploymentTemplate(template, true); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 1, Image: "grafana:1", DesiredSpec: "{}", Status: model.ReleaseStatusApplying, CreatedBy: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkApplicationUninstalled(app.ID, time.Now()); !errors.Is(err, model.ErrApplicationUninstallActive) {
		t.Fatalf("active release should block uninstall, got %v", err)
	}
	if err := st.DB().Model(&model.Release{}).Where("application_id = ?", app.ID).Update("status", model.ReleaseStatusSucceeded).Error; err != nil {
		t.Fatal(err)
	}
	resourceRef := fmt.Sprintf("template:%d", template.ID)
	if err := st.DB().Create(&model.DatabaseOperationLock{Resource: resourceRef, TaskID: 9}).Error; err != nil {
		t.Fatal(err)
	}
	if err := st.MarkApplicationUninstalled(app.ID, time.Now()); !errors.Is(err, model.ErrApplicationUninstallActive) {
		t.Fatalf("pending database task should block uninstall, got %v", err)
	}
	if err := st.DB().Where("resource = ?", resourceRef).Delete(&model.DatabaseOperationLock{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := st.MarkApplicationUninstalled(app.ID, time.Now()); err != nil {
		t.Fatalf("uninstall should succeed after active tasks finish: %v", err)
	}
}

func TestProjectArchiveRequiresUninstalledApplicationsAndBlocksReleases(t *testing.T) {
	st, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	project, _, app := seedApplicationLifecycle(t, st)
	if err := st.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 1, Image: "grafana:1", DesiredSpec: "{}", Status: model.ReleaseStatusSucceeded, CreatedBy: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ArchiveProjectWorkspace(1, project.ID); !errors.Is(err, model.ErrProjectArchiveBlocked) {
		t.Fatalf("archive should be blocked while app is running, got %v", err)
	}
	product, err := st.GetProjectWorkspace(1, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	product.Stage = model.ProductStageArchived
	if err := st.SaveProduct(product, nil, nil); !errors.Is(err, model.ErrProjectArchiveBlocked) {
		t.Fatalf("product archive should enforce uninstall requirement, got %v", err)
	}
	if err := st.MarkApplicationUninstalled(app.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	archived, err := st.ArchiveProjectWorkspace(1, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if archived.Stage != model.ProductStageArchived || archived.ArchivedAt == nil {
		t.Fatalf("archive metadata missing: %#v", archived)
	}
	if err := st.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 2, Image: "grafana:2", DesiredSpec: "{}", Status: model.ReleaseStatusDraft, CreatedBy: 1}); !errors.Is(err, model.ErrProjectArchived) {
		t.Fatalf("archived project must block releases, got %v", err)
	}
	product, err = st.GetProjectWorkspace(1, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	product.Stage = model.ProductStageOperating
	if err := st.SaveProduct(product, nil, nil); err != nil {
		t.Fatal(err)
	}
	if product.ArchivedAt != nil {
		t.Fatalf("restoring project should clear archived_at: %#v", product)
	}
	if err := st.CreateRelease(&model.Release{ApplicationID: app.ID, Sequence: 3, Image: "grafana:3", DesiredSpec: "{}", Status: model.ReleaseStatusDraft, CreatedBy: 1}); err != nil {
		t.Fatalf("restored project should allow release: %v", err)
	}
}
