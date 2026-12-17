package store

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cylism/cylism-manager/internal/model"
	auditservice "github.com/cylism/cylism-manager/internal/service/audit"
	"gorm.io/gorm"
)

// CreateProject persists a project and leaves registry ownership to the
// registry repository.
func (s *Store) CreateProject(project *model.Project) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(project).Error; err != nil {
			return err
		}
		return createProjectMetadata(tx, project)
	})
}

func (s *Store) ListProjects() ([]model.Project, error) {
	var projects []model.Project
	err := s.db.Preload("Environments").Preload("DefaultImageRegistry").Order("created_at desc, id desc").Find(&projects).Error
	return projects, err
}

func (s *Store) ListTransferredEnvironments(ownerID uint) (map[uint][]model.Environment, error) {
	type row struct {
		ManagementProjectID uint
		model.Environment
	}
	result := make(map[uint][]model.Environment)
	if ownerID == 0 {
		return result, nil
	}
	var rows []row
	err := s.db.Table("applications").Select("DISTINCT applications.management_project_id, environments.*").
		Joins("JOIN environments ON environments.id = applications.environment_id AND environments.project_id = applications.project_id").
		Joins("JOIN projects origin ON origin.id = environments.project_id").
		Joins("JOIN projects destination ON destination.id = applications.management_project_id").
		Where("origin.owner_id = ? AND destination.owner_id = ? AND origin.id <> destination.id", ownerID, ownerID).
		Order("environments.name, environments.id").Scan(&rows).Error
	for _, row := range rows {
		result[row.ManagementProjectID] = append(result[row.ManagementProjectID], row.Environment)
	}
	return result, err
}

func (s *Store) GetProject(id uint) (*model.Project, error) {
	var project model.Project
	err := s.db.Preload("Environments").Preload("DefaultImageRegistry").First(&project, id).Error
	return &project, err
}

func (s *Store) UpdateProject(project *model.Project) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(project).Error; err != nil {
			return err
		}
		return tx.Model(&model.Product{}).Where("project_id = ?", project.ID).Updates(map[string]interface{}{"name": project.Name, "summary": project.Description, "owner_id": project.OwnerID}).Error
	})
}

func (s *Store) DeleteProject(id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var project model.Project
		if err := tx.First(&project, id).Error; err != nil {
			return err
		}
		store := &Store{db: tx}
		environments, err := store.CountProjectEnvironments(id)
		if err != nil {
			return err
		}
		applications, err := store.CountProjectApplications(id)
		if err != nil {
			return err
		}
		if environments > 0 || applications > 0 {
			return model.ErrProjectWorkspaceConflict
		}
		var ids []uint
		if err := tx.Model(&model.Product{}).Where("project_id = ?", id).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if _, err := deleteProducts(tx, project.OwnerID, ids); err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", id).Delete(&model.ProductProject{}).Error; err != nil {
			return err
		}
		return tx.Delete(&project).Error
	})
}

func (s *Store) CountProjectEnvironments(projectID uint) (int64, error) {
	var count int64
	err := s.db.Model(&model.Environment{}).Where("project_id = ?", projectID).Count(&count).Error
	return count, err
}

func (s *Store) CountProjectApplications(projectID uint) (int64, error) {
	var count int64
	err := s.db.Model(&model.Application{}).Where("project_id = ? OR management_project_id = ?", projectID, projectID).Count(&count).Error
	return count, err
}

func (s *Store) CreateEnvironment(environment *model.Environment) error {
	if environment == nil {
		return errors.New("environment is required")
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := ensureNamespaceAvailable(tx, environment.ClusterID, environment.Namespace, 0); err != nil {
			return err
		}
		return tx.Create(environment).Error
	})
}

func (s *Store) ListEnvironments(projectID uint) ([]model.Environment, error) {
	var environments []model.Environment
	err := s.db.Where("project_id = ?", projectID).Order("created_at asc, id asc").Find(&environments).Error
	return environments, err
}

func (s *Store) GetEnvironment(projectID, environmentID uint) (*model.Environment, error) {
	var environment model.Environment
	err := s.db.Where("project_id = ?", projectID).First(&environment, environmentID).Error
	return &environment, err
}

func (s *Store) UpdateEnvironment(environment *model.Environment) error {
	if environment == nil {
		return errors.New("environment is required")
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var current model.Environment
		if err := tx.First(&current, environment.ID).Error; err != nil {
			return err
		}
		if current.Namespace != environment.Namespace || current.ClusterID != environment.ClusterID {
			if err := ensureNoAnchoredIngress(tx, environment.ID); err != nil {
				return err
			}
			if err := ensureNoEnvironmentNamespaceMaintenance(tx, environment.ID); err != nil {
				return err
			}
		}
		if err := ensureNamespaceAvailable(tx, environment.ClusterID, environment.Namespace, environment.ID); err != nil {
			return err
		}
		return tx.Save(environment).Error
	})
	if err != nil {
		return err
	}
	return s.ReconcileEnvironmentNamespaceUniqueness()
}

func (s *Store) DeleteEnvironment(id uint) error {
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := ensureNoAnchoredIngress(tx, id); err != nil {
			return err
		}
		if err := ensureNoEnvironmentNamespaceMaintenance(tx, id); err != nil {
			return err
		}
		if err := tx.Where("environment_id = ?", id).Delete(&model.EnvironmentDatabaseBinding{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.Environment{}, id).Error
	}); err != nil {
		return err
	}
	return s.ReconcileEnvironmentNamespaceUniqueness()
}

// EnsureNamespaceAvailable validates an intended namespace binding before Kubernetes is mutated.
func (s *Store) EnsureNamespaceAvailable(namespace string, excludeEnvironmentID uint, clusterID ...uint) error {
	var id uint
	if len(clusterID) > 0 {
		id = clusterID[0]
	}
	return ensureNamespaceAvailable(s.db, id, namespace, excludeEnvironmentID)
}

func ensureNamespaceAvailable(db *gorm.DB, clusterID uint, namespace string, excludeEnvironmentID uint) error {
	var existing model.Environment
	query := db.Where("cluster_id = ? AND namespace = ?", clusterID, namespace)
	if excludeEnvironmentID != 0 {
		query = query.Where("id <> ?", excludeEnvironmentID)
	}
	if err := query.Order("id asc").First(&existing).Error; err == nil {
		return &model.NamespaceConflictError{ClusterID: clusterID, Namespace: namespace, EnvironmentID: existing.ID, ProjectID: existing.ProjectID}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return nil
}

// ListEnvironmentNamespaceConflicts returns duplicate legacy namespace bindings.
func (s *Store) ListEnvironmentNamespaceConflicts() ([]model.NamespaceConflict, error) {
	type duplicate struct {
		ClusterID uint
		Namespace string
	}
	var duplicates []duplicate
	if err := s.db.Model(&model.Environment{}).
		Select("cluster_id, namespace").
		Where("namespace <> ''").
		Group("cluster_id, namespace").
		Having("COUNT(*) > 1").
		Order("cluster_id asc, namespace asc").
		Find(&duplicates).Error; err != nil {
		return nil, err
	}
	conflicts := make([]model.NamespaceConflict, 0, len(duplicates))
	for _, duplicate := range duplicates {
		var environments []model.Environment
		if err := s.db.Where("cluster_id = ? AND namespace = ?", duplicate.ClusterID, duplicate.Namespace).Order("project_id asc, id asc").Find(&environments).Error; err != nil {
			return nil, err
		}
		for index := range environments {
			environments[index].NamespaceConflict = true
		}
		conflicts = append(conflicts, model.NamespaceConflict{ClusterID: duplicate.ClusterID, Namespace: duplicate.Namespace, Environments: environments})
	}
	return conflicts, nil
}

func (s *Store) IsEnvironmentNamespaceConflicted(namespace string, clusterID ...uint) (bool, error) {
	var id uint
	if len(clusterID) > 0 {
		id = clusterID[0]
	}
	var count int64
	if err := s.db.Model(&model.Environment{}).Where("cluster_id = ? AND namespace = ?", id, namespace).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 1, nil
}

// ReconcileEnvironmentNamespaceUniqueness creates the database backstop only after legacy duplicates are resolved.
func (s *Store) ReconcileEnvironmentNamespaceUniqueness() error {
	if err := s.db.Exec("DROP INDEX IF EXISTS idx_environments_namespace_unique").Error; err != nil {
		return err
	}
	conflicts, err := s.ListEnvironmentNamespaceConflicts()
	if err != nil || len(conflicts) > 0 {
		return err
	}
	return s.db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_environments_cluster_namespace_unique ON environments(cluster_id, namespace)").Error
}

func (s *Store) CountEnvironmentApplications(environmentID uint) (int64, error) {
	var count int64
	err := s.db.Model(&model.Application{}).Where("environment_id = ?", environmentID).Count(&count).Error
	return count, err
}

func (s *Store) CreateApplication(application *model.Application) error {
	if err := application.SetCapabilities(application.Capabilities); err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := checkNamespaceMoveDestination(tx, application.EnvironmentID, application.Name, 0); err != nil {
			return err
		}
		var anchors int64
		if err := tx.Model(&model.Application{}).Where("ingress_environment_id = ? AND name = ?", application.EnvironmentID, application.Name).Count(&anchors).Error; err != nil {
			return err
		}
		if anchors != 0 {
			return fmt.Errorf("同名应用仍使用此环境的域名入口")
		}
		return tx.Create(application).Error
	})
}

// DeleteUnreleasedApplication removes a draft component and its local configuration.
// Released components need a separate uninstall workflow to remove cluster resources.
func (s *Store) DeleteUnreleasedApplication(id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var app model.Application
		if err := tx.First(&app, id).Error; err != nil {
			return err
		}
		var releases, endpoints int64
		if err := tx.Model(&model.Release{}).Where("application_id = ?", id).Count(&releases).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.ApplicationEndpoint{}).Where("application_id = ?", id).Count(&endpoints).Error; err != nil {
			return err
		}
		if releases != 0 || endpoints != 0 {
			return model.ErrApplicationRequiresUninstall
		}
		var links []model.ApplicationCatalogInstallationComponent
		if err := tx.Where("application_id = ?", id).Find(&links).Error; err != nil {
			return err
		}
		for _, link := range links {
			if err := tx.Delete(&link).Error; err != nil {
				return err
			}
			var replacement model.ApplicationCatalogInstallationComponent
			err := tx.Where("installation_id = ?", link.InstallationID).Order("id asc").First(&replacement).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if err := tx.Delete(&model.ApplicationCatalogInstallation{}, link.InstallationID).Error; err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else if link.IsEntry {
				if err := tx.Model(&model.ApplicationCatalogInstallationComponent{}).Where("id = ?", replacement.ID).Update("is_entry", true).Error; err != nil {
					return err
				}
				if err := tx.Model(&model.ApplicationCatalogInstallation{}).Where("id = ?", link.InstallationID).Update("entry_application_id", replacement.ApplicationID).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Where("application_id = ?", id).Delete(&model.ApplicationDeploymentTemplate{}).Error; err != nil {
			return err
		}
		if err := tx.Where("application_id = ?", id).Delete(&model.DatabaseBinding{}).Error; err != nil {
			return err
		}
		if err := tx.Where("application_id = ?", id).Delete(&model.ApplicationManagedFile{}).Error; err != nil {
			return err
		}
		if err := tx.Where("application_id = ?", id).Delete(&model.ApplicationDeployWebhook{}).Error; err != nil {
			return err
		}
		if err := tx.Where("application_id = ?", id).Delete(&model.ApplicationDeployWebhookNonce{}).Error; err != nil {
			return err
		}
		return tx.Delete(&app).Error
	})
}

func (s *Store) GetApplication(id uint) (*model.Application, error) {
	var application model.Application
	err := s.db.Preload("Project.DefaultImageRegistry").Preload("Environment").Preload("Endpoints", func(db *gorm.DB) *gorm.DB { return db.Order("id asc") }).First(&application, id).Error
	if err == nil {
		application.LoadCapabilities()
	}
	return &application, err
}

func (s *Store) GetApplicationByEnvironmentName(environmentID uint, name string) (*model.Application, error) {
	var application model.Application
	err := s.db.Preload("Project.DefaultImageRegistry").Preload("Environment").Where("environment_id = ? AND name = ?", environmentID, name).First(&application).Error
	if err == nil {
		application.LoadCapabilities()
	}
	return &application, err
}

func (s *Store) ListApplications(scope ...uint) ([]model.Application, error) {
	var applications []model.Application
	query := s.db.Preload("Project.DefaultImageRegistry").Preload("Environment").Preload("Endpoints", func(db *gorm.DB) *gorm.DB { return db.Order("id asc") }).Order("created_at desc, id desc")
	if len(scope) > 0 && scope[0] != 0 {
		query = query.Where("project_id = ?", scope[0])
	}
	if len(scope) > 1 && scope[1] != 0 {
		query = query.Where("environment_id = ?", scope[1])
	}
	err := query.Find(&applications).Error
	if err == nil {
		for index := range applications {
			applications[index].LoadCapabilities()
		}
	}
	return applications, err
}

func (s *Store) CreateApplicationEndpoint(endpoint *model.ApplicationEndpoint) error {
	return s.db.Create(endpoint).Error
}

func (s *Store) ListApplicationEndpoints(applicationID uint) ([]model.ApplicationEndpoint, error) {
	var endpoints []model.ApplicationEndpoint
	err := s.db.Where("application_id = ?", applicationID).Order("id asc").Find(&endpoints).Error
	return endpoints, err
}

func (s *Store) GetApplicationEndpoint(applicationID, endpointID uint) (*model.ApplicationEndpoint, error) {
	var endpoint model.ApplicationEndpoint
	err := s.db.Where("application_id = ? AND id = ?", applicationID, endpointID).First(&endpoint).Error
	return &endpoint, err
}

func (s *Store) UpdateApplicationEndpoint(endpoint *model.ApplicationEndpoint) error {
	return s.db.Save(endpoint).Error
}

func (s *Store) DeleteApplicationEndpoint(applicationID, endpointID uint) error {
	return s.db.Where("application_id = ? AND id = ?", applicationID, endpointID).Delete(&model.ApplicationEndpoint{}).Error
}

func (s *Store) GetApplicationDeploymentTemplate(applicationID, templateID uint) (*model.ApplicationDeploymentTemplate, error) {
	var template model.ApplicationDeploymentTemplate
	err := s.db.Where("application_id = ? AND id = ?", applicationID, templateID).First(&template).Error
	return &template, err
}

func (s *Store) GetDatabaseBindingForTemplate(templateID uint) (*model.DatabaseBinding, error) {
	var binding model.DatabaseBinding
	err := s.db.Where("template_id = ?", templateID).Order("CASE WHEN role = 'primary' THEN 0 WHEN prefix = 'DATABASE' THEN 1 ELSE 2 END, id").First(&binding).Error
	return &binding, err
}

func (s *Store) ListDatabaseBindingsForTemplate(templateID uint) ([]model.DatabaseBinding, error) {
	var bindings []model.DatabaseBinding
	err := s.db.Where("template_id = ?", templateID).Order("CASE WHEN role = 'primary' THEN 0 WHEN prefix = 'DATABASE' THEN 1 ELSE 2 END, prefix").Find(&bindings).Error
	return bindings, err
}

func (s *Store) GetDatabaseInstance(id uint) (*model.DatabaseInstance, error) {
	var instance model.DatabaseInstance
	err := s.db.First(&instance, id).Error
	return &instance, err
}

func (s *Store) GetDefaultApplicationDeploymentTemplate(applicationID uint) (*model.ApplicationDeploymentTemplate, error) {
	var application model.Application
	if err := s.db.First(&application, applicationID).Error; err != nil {
		return nil, err
	}
	if application.DefaultDeploymentTemplateID == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return s.GetApplicationDeploymentTemplate(applicationID, *application.DefaultDeploymentTemplateID)
}

func (s *Store) ListApplicationDeploymentTemplates(applicationID uint) ([]model.ApplicationDeploymentTemplate, error) {
	var templates []model.ApplicationDeploymentTemplate
	err := s.db.Where("application_id = ?", applicationID).Order("created_at asc, id asc").Find(&templates).Error
	return templates, err
}

func (s *Store) CreateApplicationDeploymentTemplate(template *model.ApplicationDeploymentTemplate, makeDefault bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		enabled := template.Enabled
		template.Revision = 1
		if err := tx.Create(template).Error; err != nil {
			return err
		}
		if !enabled {
			if err := tx.Model(template).Update("enabled", false).Error; err != nil {
				return err
			}
			template.Enabled = false
		}
		if makeDefault {
			return tx.Model(&model.Application{}).Where("id = ?", template.ApplicationID).Update("default_deployment_template_id", template.ID).Error
		}
		return nil
	})
}

func (s *Store) UpdateApplicationDeploymentTemplate(template *model.ApplicationDeploymentTemplate) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var current model.ApplicationDeploymentTemplate
		if err := tx.Where("id = ? AND application_id = ?", template.ID, template.ApplicationID).First(&current).Error; err != nil {
			return err
		}
		template.CreatedAt = current.CreatedAt
		template.Revision = current.Revision + 1
		return tx.Save(template).Error
	})
}

// UpdateApplicationDeploymentTemplateIfRevision updates a template only when
// the caller still has the revision it read. Template content is the
// declarative source of truth for generated ConfigMaps.
func (s *Store) UpdateApplicationDeploymentTemplateIfRevision(template *model.ApplicationDeploymentTemplate, expectedRevision uint) error {
	result := s.db.Model(template).
		Where("application_id = ? AND revision = ?", template.ApplicationID, expectedRevision).
		Select("Name", "Description", "Enabled", "DefaultVersion", "Spec", "EncryptedSecrets", "UpdatedBy", "Revision", "UpdatedAt").
		Updates(map[string]any{
			"Name": template.Name, "Description": template.Description, "Enabled": template.Enabled,
			"DefaultVersion": template.DefaultVersion, "Spec": template.Spec, "EncryptedSecrets": template.EncryptedSecrets,
			"UpdatedBy": template.UpdatedBy, "Revision": expectedRevision + 1,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var current model.ApplicationDeploymentTemplate
		if err := s.db.Select("revision").Where("id = ? AND application_id = ?", template.ID, template.ApplicationID).First(&current).Error; err != nil {
			return err
		}
		return &model.TemplateRevisionConflictError{Current: current.Revision, Expected: expectedRevision}
	}
	return nil
}

func (s *Store) SaveDeploymentTemplateEdit(template *model.ApplicationDeploymentTemplate, revision uint, files []model.ApplicationManagedFile, event *auditservice.AuditEventInput) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var pending int64
		if err := tx.Model(&model.DatabaseOperationLock{}).Where("resource = ?", fmt.Sprintf("template:%d", template.ID)).Count(&pending).Error; err != nil {
			return err
		}
		if pending != 0 {
			return fmt.Errorf("上线模板有数据库任务正在处理，请等待任务完成或终止任务")
		}
		store := &Store{db: tx}
		if err := store.UpdateApplicationDeploymentTemplateIfRevision(template, revision); err != nil {
			return err
		}
		var app model.Application
		if err := tx.Select("default_deployment_template_id").First(&app, template.ApplicationID).Error; err != nil {
			return err
		}
		if app.DefaultDeploymentTemplateID != nil && *app.DefaultDeploymentTemplateID == template.ID {
			bindings := make(map[string]struct{}, len(files))
			for _, file := range files {
				bindings[file.BindingKey()] = struct{}{}
				if err := store.UpsertApplicationManagedFile(&file); err != nil {
					return err
				}
			}
			if err := store.DisableApplicationManagedFilesNotIn(template.ApplicationID, bindings); err != nil {
				return err
			}
		}
		if event != nil {
			return auditservice.NewService(store).Record(*event)
		}
		return nil
	})
}

func (s *Store) SetDefaultApplicationDeploymentTemplate(applicationID, templateID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var template model.ApplicationDeploymentTemplate
		if err := tx.Where("id = ? AND application_id = ? AND enabled = ?", templateID, applicationID, true).First(&template).Error; err != nil {
			return err
		}
		return tx.Model(&model.Application{}).Where("id = ?", applicationID).Update("default_deployment_template_id", templateID).Error
	})
}

func (s *Store) DeleteApplicationDeploymentTemplate(applicationID, templateID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var tasks int64
		if err := tx.Model(&model.DatabaseOperationLock{}).Where("resource = ?", fmt.Sprintf("template:%d", templateID)).Count(&tasks).Error; err != nil {
			return err
		}
		if tasks > 0 {
			return fmt.Errorf("上线模板存在数据库任务，请先结束任务")
		}
		var releases int64
		if err := tx.Model(&model.Release{}).Where("template_id = ?", templateID).Count(&releases).Error; err != nil {
			return err
		}
		if releases > 0 {
			return fmt.Errorf("该模板已有关联发布记录，无法删除")
		}
		if err := tx.Where("id = ? AND application_id = ?", templateID, applicationID).Delete(&model.ApplicationDeploymentTemplate{}).Error; err != nil {
			return err
		}
		if err := tx.Where("template_id = ?", templateID).Delete(&model.DatabaseBinding{}).Error; err != nil {
			return err
		}
		return tx.Model(&model.Application{}).Where("id = ? AND default_deployment_template_id = ?", applicationID, templateID).Update("default_deployment_template_id", nil).Error
	})
}

func (s *Store) CountApplicationEndpointsByDomain(domainID uint) (int64, error) {
	var count int64
	err := s.db.Model(&model.ApplicationEndpoint{}).Where("domain_id = ?", domainID).Count(&count).Error
	return count, err
}

func (s *Store) CountApplicationEndpointRoute(domainID uint, path string, exceptEndpointID uint) (int64, error) {
	var count int64
	// Metadata-only bindings describe an address for non-HTTP protocols and do
	// not occupy an HTTP Ingress route.
	query := s.db.Model(&model.ApplicationEndpoint{}).Where("domain_id = ? AND path = ? AND (ingress_mode IS NULL OR ingress_mode <> ?)", domainID, path, "metadata")
	if exceptEndpointID != 0 {
		query = query.Where("id <> ?", exceptEndpointID)
	}
	err := query.Count(&count).Error
	return count, err
}

type fileMountReferenceSpec struct {
	FileMounts []struct {
		SourceType string `json:"source_type"`
		SourceName string `json:"source_name"`
	} `json:"file_mounts"`
}

// ListResourceReferences finds application templates and releases that mount
// a named resource in the requested environment.
func (s *Store) ListResourceReferences(namespace, sourceType, sourceName string) ([]model.ResourceReference, error) {
	return s.listResourceReferences(nil, namespace, sourceType, sourceName)
}

func (s *Store) ListResourceReferencesForCluster(clusterID uint, namespace, sourceType, sourceName string) ([]model.ResourceReference, error) {
	return s.listResourceReferences(&clusterID, namespace, sourceType, sourceName)
}

func (s *Store) listResourceReferences(clusterID *uint, namespace, sourceType, sourceName string) ([]model.ResourceReference, error) {
	var applications []model.Application
	if err := s.db.Preload("Environment").Find(&applications).Error; err != nil {
		return nil, err
	}
	applicationByID := make(map[uint]model.Application)
	applicationIDs := make([]uint, 0, len(applications))
	for _, app := range applications {
		if app.Environment.Namespace == namespace && (clusterID == nil || app.Environment.ClusterID == *clusterID) {
			applicationByID[app.ID] = app
			applicationIDs = append(applicationIDs, app.ID)
		}
	}
	if len(applicationIDs) == 0 {
		return []model.ResourceReference{}, nil
	}
	var templates []model.ApplicationDeploymentTemplate
	if err := s.db.Where("application_id IN ?", applicationIDs).Find(&templates).Error; err != nil {
		return nil, err
	}
	var releases []model.Release
	if err := s.db.Where("application_id IN ?", applicationIDs).Find(&releases).Error; err != nil {
		return nil, err
	}
	matches := func(raw string) bool {
		var spec fileMountReferenceSpec
		if json.Unmarshal([]byte(raw), &spec) != nil {
			return false
		}
		for _, mount := range spec.FileMounts {
			if mount.SourceType == sourceType && mount.SourceName == sourceName {
				return true
			}
		}
		return false
	}
	result := make([]model.ResourceReference, 0)
	for _, template := range templates {
		if matches(template.Spec) {
			app := applicationByID[template.ApplicationID]
			result = append(result, model.ResourceReference{ApplicationID: app.ID, ApplicationName: app.Name, Kind: "template", Name: template.Name})
		}
	}
	for _, release := range releases {
		if matches(release.DesiredSpec) {
			app := applicationByID[release.ApplicationID]
			result = append(result, model.ResourceReference{ApplicationID: app.ID, ApplicationName: app.Name, Kind: "release", Name: fmt.Sprintf("Release #%d", release.Sequence)})
		}
	}
	return result, nil
}
