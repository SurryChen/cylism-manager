package store

import (
	"fmt"

	"github.com/cylism/cylism-manager/internal/model"
	auditservice "github.com/cylism/cylism-manager/internal/service/audit"
	"gorm.io/gorm"
)

// CopyApplication creates an independent draft and all its configuration in one transaction.
func (s *Store) CopyApplication(input model.ApplicationCopy, event auditservice.AuditEventInput) (*model.Application, error) {
	var copied *model.Application
	err := s.db.Transaction(func(tx *gorm.DB) error {
		store := &Store{db: tx}
		source, err := store.GetApplication(input.Source.ID)
		if err != nil {
			return err
		}
		target, err := store.GetEnvironment(source.ProjectID, input.Target.ID)
		if err != nil {
			return err
		}
		if input.OwnerID == 0 || source.Project.OwnerID != input.OwnerID || source.OwningProjectID() != source.ProjectID || source.EnvironmentID == target.ID || target.ClusterID == 0 ||
			!source.UpdatedAt.Equal(input.Source.UpdatedAt) || source.EnvironmentID != input.Source.EnvironmentID || !target.UpdatedAt.Equal(input.Target.UpdatedAt) {
			return fmt.Errorf("%w：应用或目标环境已变更，请重新打开复制窗口", model.ErrApplicationCopyConflict)
		}
		if err := ensureNamespaceAvailable(tx, target.ClusterID, target.Namespace, target.ID); err != nil {
			return fmt.Errorf("%w：目标环境命名空间冲突，请先处理冲突", model.ErrApplicationCopyConflict)
		}
		if source.Environment.ClusterID == target.ClusterID && source.Environment.Namespace == target.Namespace {
			return fmt.Errorf("%w：目标环境必须使用独立命名空间", model.ErrApplicationCopyConflict)
		}
		templates, err := store.ListApplicationDeploymentTemplates(source.ID)
		if err != nil {
			return err
		}
		if len(templates) != len(input.Templates) || len(templates) != len(input.TemplateCopies) {
			return fmt.Errorf("%w：上线模板已变更，请重新复制", model.ErrApplicationCopyConflict)
		}
		copied = &model.Application{ProjectID: source.ProjectID, EnvironmentID: target.ID, Name: source.Name,
			WorkloadKind: source.WorkloadKind, Capabilities: source.Capabilities, CreatedBy: input.OwnerID}
		if err := store.CreateApplication(copied); err != nil {
			return fmt.Errorf("%w：无法在目标环境使用该应用名称，请检查同名应用或未完成的迁移任务", model.ErrApplicationCopyConflict)
		}
		for index, current := range templates {
			expected := input.Templates[index]
			if current.ID != expected.ID || current.Revision != expected.Revision || current.Spec != expected.Spec || current.EncryptedSecrets != expected.EncryptedSecrets || !current.UpdatedAt.Equal(expected.UpdatedAt) {
				return fmt.Errorf("%w：上线模板已变更，请重新复制", model.ErrApplicationCopyConflict)
			}
			template := input.TemplateCopies[index]
			template.ApplicationID = copied.ID
			makeDefault := source.DefaultDeploymentTemplateID != nil && current.ID == *source.DefaultDeploymentTemplateID
			if err := store.CreateApplicationDeploymentTemplate(&template, makeDefault); err != nil {
				return err
			}
			if makeDefault {
				copied.DefaultDeploymentTemplateID = &template.ID
			}
		}
		for _, file := range input.ManagedFiles {
			file.ApplicationID = copied.ID
			if err := store.CreateApplicationManagedFile(&file); err != nil {
				return err
			}
		}
		event.ResourceID = copied.ID
		return auditservice.NewService(store).Record(event)
	})
	if err != nil {
		return nil, err
	}
	return copied, nil
}
