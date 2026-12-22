package store

import (
	"errors"
	"fmt"
	"slices"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

// CheckApplicationNamespaceMove validates that the application can move its
// runtime to the target environment. Target environments may belong to any
// project owned by the same owner.
func (s *Store) CheckApplicationNamespaceMove(move model.ApplicationNamespaceMove) error {
	_, _, err := s.checkApplicationNamespaceMove(move)
	return err
}

func (s *Store) checkApplicationNamespaceMove(move model.ApplicationNamespaceMove) (*model.Application, *model.Environment, error) {
	app, err := s.GetApplication(move.ApplicationID)
	if err != nil {
		return nil, nil, err
	}
	if move.OwnerID == 0 || app.Project.OwnerID != move.OwnerID {
		return nil, nil, gorm.ErrRecordNotFound
	}
	var target model.Environment
	if err := s.db.First(&target, move.TargetEnvironmentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, fmt.Errorf("%w: 目标环境不存在", model.ErrApplicationMigrationTarget)
		}
		return nil, nil, err
	}
	var project model.Project
	if err := s.db.First(&project, target.ProjectID).Error; err != nil {
		return nil, nil, fmt.Errorf("%w: 目标项目不存在", model.ErrApplicationMigrationTarget)
	}
	if project.OwnerID != move.OwnerID || target.ClusterID == 0 || target.ClusterID != app.Environment.ClusterID || target.Namespace == "" {
		return nil, nil, fmt.Errorf("%w: 目标环境必须属于同一所有者且绑定同一集群", model.ErrApplicationMigrationTarget)
	}
	if app.IngressEnvironmentID != 0 || app.IngressNamespace != "" {
		return nil, nil, fmt.Errorf("应用仍保留旧版跨环境入口 %s，请先完成入口迁移", app.IngressNamespace)
	}
	if app.EnvironmentID == target.ID {
		return app, &target, nil
	}
	if app.EnvironmentID != move.SourceEnvironmentID || app.Environment.Namespace == target.Namespace {
		return nil, nil, model.ErrApplicationNamespaceMoveChanged
	}
	if err := ensureNamespaceAvailable(s.db, target.ClusterID, target.Namespace, target.ID); err != nil {
		return nil, nil, fmt.Errorf("目标命名空间冲突: %w", err)
	}
	var latest model.Release
	if err := s.db.Where("application_id = ? AND status = ?", app.ID, model.ReleaseStatusSucceeded).Order("sequence DESC").First(&latest).Error; err != nil {
		return nil, nil, err
	}
	if latest.ID != move.ReleaseID {
		return nil, nil, model.ErrApplicationNamespaceMoveChanged
	}
	if err := ensureNoActiveRelease(s.db, app.ID); err != nil {
		return nil, nil, err
	}
	var existing int64
	if err := s.db.Model(&model.Application{}).Where("environment_id = ? AND name = ? AND id <> ?", target.ID, app.Name, app.ID).Count(&existing).Error; err != nil {
		return nil, nil, err
	}
	if existing > 0 {
		return nil, nil, model.ErrApplicationNamespaceMoveChanged
	}
	if err := checkNamespaceMoveDestination(s.db, target.ID, app.Name, app.ID); err != nil {
		return nil, nil, err
	}
	return app, &target, nil
}

func ensureNoActiveRelease(db *gorm.DB, applicationID uint) error {
	var active int64
	if err := db.Model(&model.Release{}).Where("application_id = ? AND status NOT IN ?", applicationID, []string{
		model.ReleaseStatusSucceeded, model.ReleaseStatusFailed, model.ReleaseStatusRolledBack,
	}).Count(&active).Error; err != nil {
		return err
	}
	if active > 0 {
		return fmt.Errorf("%w: 应用有正在进行的发布，请在发布完成后重试", model.ErrApplicationMigrationConflict)
	}
	return nil
}

func checkNamespaceMoveDestination(db *gorm.DB, environmentID uint, name string, applicationID uint) error {
	var reservations int64
	err := db.Table("application_migrations").
		Joins("JOIN applications ON applications.id = application_migrations.application_id").
		Where("application_migrations.status = ? AND application_migrations.target_environment_id = ? AND applications.name = ? AND applications.id <> ?",
			model.MigrationStatusActive, environmentID, name, applicationID).
		Count(&reservations).Error
	if err != nil {
		return err
	}
	if reservations != 0 {
		return model.ErrApplicationNamespaceMaintenanceActive
	}
	return nil
}

// AdoptApplicationNamespace updates runtime ownership and domain bindings in
// one transaction after the migration handler has verified the target.
func (s *Store) AdoptApplicationNamespace(move model.ApplicationNamespaceMove) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		app, target, err := (&Store{db: tx}).checkApplicationNamespaceMove(move)
		if err != nil {
			return err
		}
		if app.EnvironmentID == target.ID {
			return nil
		}
		domains, err := (&Store{db: tx}).planApplicationNamespaceMoveDomains(app, target)
		if err != nil {
			return err
		}
		if !slices.Equal(domains, move.DomainIDs) {
			return model.ErrApplicationNamespaceMoveChanged
		}
		result := tx.Model(&model.Application{}).Where("id = ? AND environment_id = ? AND project_id = ?", app.ID, move.SourceEnvironmentID, app.ProjectID).
			Updates(map[string]interface{}{"project_id": target.ProjectID, "environment_id": target.ID})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return model.ErrApplicationNamespaceMoveChanged
		}
		for _, id := range move.DomainIDs {
			result := tx.Model(&model.ManagedDomain{}).Where("id = ? AND environment_id = ?", id, app.EnvironmentID).
				Updates(map[string]interface{}{"environment_id": target.ID, "namespace": target.Namespace})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return model.ErrApplicationNamespaceMoveChanged
			}
		}
		return nil
	})
}

// PlanApplicationNamespaceMoveDomains returns domains owned exclusively by the
// migrating application whose binding must follow it to the target environment.
func (s *Store) PlanApplicationNamespaceMoveDomains(move model.ApplicationNamespaceMove) ([]uint, error) {
	app, target, err := s.checkApplicationNamespaceMove(move)
	if err != nil {
		return nil, err
	}
	return s.planApplicationNamespaceMoveDomains(app, target)
}

func (s *Store) planApplicationNamespaceMoveDomains(app *model.Application, target *model.Environment) ([]uint, error) {
	var domains []uint
	for _, endpoint := range app.Endpoints {
		if endpoint.DomainID != 0 && !slices.Contains(domains, endpoint.DomainID) {
			domains = append(domains, endpoint.DomainID)
		}
	}
	slices.Sort(domains)
	var transfer []uint
	for _, id := range domains {
		domain, err := s.GetManagedDomain(id)
		if err != nil {
			return nil, err
		}
		var bindings []struct {
			ApplicationID uint
			Mode          string
		}
		if err := s.db.Table("application_endpoints").
			Select("application_endpoints.application_id, application_endpoints.ingress_mode AS mode").
			Where("application_endpoints.domain_id = ?", id).Scan(&bindings).Error; err != nil {
			return nil, err
		}
		ingressOwner := uint(0)
		for _, binding := range bindings {
			if binding.ApplicationID != app.ID {
				return nil, fmt.Errorf("域名 %s 还关联其他应用，不能随本次迁移移动，请先解除共享", domain.Hostname)
			}
			if binding.Mode == "metadata" {
				continue
			}
			if ingressOwner != 0 && ingressOwner != binding.ApplicationID {
				return nil, fmt.Errorf("域名 %s 有多个 Ingress 应用，需要单独处理", domain.Hostname)
			}
			ingressOwner = binding.ApplicationID
		}
		switch domain.EnvironmentID {
		case target.ID:
			continue
		case app.EnvironmentID:
			if ingressOwner == app.ID {
				transfer = append(transfer, id)
			} else {
				return nil, fmt.Errorf("域名 %s 的 Ingress 归属与应用不一致", domain.Hostname)
			}
		default:
			return nil, fmt.Errorf("域名 %s 仍属于其他运行环境，需要先处理", domain.Hostname)
		}
	}
	return transfer, nil
}

func ensureNoAnchoredIngress(tx *gorm.DB, environmentID uint) error {
	var count int64
	if err := tx.Model(&model.Application{}).Where("ingress_environment_id = ?", environmentID).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("环境仍承载应用入口或证书，不能删除或变更命名空间")
	}
	return nil
}
