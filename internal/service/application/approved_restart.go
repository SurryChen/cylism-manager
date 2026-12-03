package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

type approvedRestartRepository interface {
	FindApprovedRestart(context.Context, model.ApprovedRestart) (*model.Release, error)
	CreateApprovedRestart(context.Context, *model.Release, model.ApprovedRestart) (bool, error)
}

type RestartPreview struct {
	Binding, Image, Version, Template string
	TemplateRevision, SourceReleaseID uint
	Replicas                          int32
}

func (w *ReleaseWorkflow) restartTarget(app *model.Application) (*model.ApplicationDeploymentTemplate, *model.Release, error) {
	// This tool uses the Deployment rolling update path.
	if app.WorkloadKind != WorkloadKindDeployment {
		return nil, nil, fmt.Errorf("此工具仅支持 Deployment 应用")
	}
	template, err := w.repository.GetDefaultApplicationDeploymentTemplate(app.ID)
	if err != nil || !template.Enabled {
		return nil, nil, fmt.Errorf("应用没有可用的默认上线模板")
	}
	releases, err := w.repository.ListReleases(app.ID)
	if err != nil {
		return nil, nil, err
	}
	if len(releases) == 0 || releases[0].Status != model.ReleaseStatusSucceeded {
		return nil, nil, model.ErrApprovedRestartStale
	}
	for _, release := range releases {
		switch release.Status {
		case model.ReleaseStatusSucceeded, model.ReleaseStatusFailed, model.ReleaseStatusRolledBack:
		default:
			return nil, nil, model.ErrApprovedRestartStale
		}
	}
	return template, &releases[0], nil
}

func (w *ReleaseWorkflow) approvedRestartSpec(app *model.Application, template *model.ApplicationDeploymentTemplate, active *model.Release) (ReleaseSpec, error) {
	spec, err := w.restartSpec(app, template, active)
	if err != nil {
		return ReleaseSpec{}, err
	}
	if deploymentRequiresRecreate(spec) || spec.Image != active.Image {
		return ReleaseSpec{}, model.ErrApprovedRestartStale
	}
	return spec, nil
}

func (w *ReleaseWorkflow) PreviewApprovedRestart(app *model.Application, settingsDigest string) (RestartPreview, error) {
	template, active, err := w.restartTarget(app)
	if err != nil {
		return RestartPreview{}, err
	}
	spec, err := w.approvedRestartSpec(app, template, active)
	if err != nil {
		return RestartPreview{}, err
	}
	if issues := ValidateReleaseSpec(spec); len(issues) > 0 {
		return RestartPreview{}, fmt.Errorf("发布定义无效: %s", issues[0].Message)
	}
	return RestartPreview{
		Binding: model.RestartBinding(app, template, active, settingsDigest),
		Image:   spec.Image, Version: spec.Version, Template: template.Name,
		TemplateRevision: template.Revision, SourceReleaseID: active.ID, Replicas: spec.Replicas,
	}, nil
}

// RequestApprovedRestart is called only after the transport verifies the approval
// and the business scope. The store repeats the state checks at commit time.
func (w *ReleaseWorkflow) RequestApprovedRestart(ctx context.Context, app *model.Application, operation model.ApprovedRestart) (*model.Release, error) {
	repo, ok := w.repository.(approvedRestartRepository)
	if !ok {
		return nil, fmt.Errorf("发布存储不支持工具审批")
	}
	existing, err := repo.FindApprovedRestart(ctx, operation)
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return existing, err
	}
	template, active, err := w.restartTarget(app)
	if err != nil {
		// A concurrent request may have created the operation while we resolved
		// the restart target. Return its release if the authorization matches.
		existing, lookupErr := repo.FindApprovedRestart(ctx, operation)
		if !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
			return existing, lookupErr
		}
		return nil, err
	}
	if model.RestartBinding(app, template, active, operation.SettingsDigest) != operation.PreviewBinding {
		return nil, model.ErrApprovedRestartStale
	}
	spec, err := w.approvedRestartSpec(app, template, active)
	if err != nil {
		return nil, err
	}
	service := NewService(w.repository, w.applier)
	if err := service.preflightSubmission(ctx, app.ID, spec); err != nil {
		return nil, err
	}
	release, err := service.prepareRelease(app.ID, 0, spec)
	if err != nil {
		return nil, err
	}
	created, err := repo.CreateApprovedRestart(ctx, release, operation)
	if err != nil {
		return nil, err
	}
	if created {
		w.ExecuteAsync(ctx, app, &PreparedRelease{Release: release, Spec: spec, Service: service})
	}
	return release, nil
}
