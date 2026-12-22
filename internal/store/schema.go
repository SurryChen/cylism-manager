package store

import (
	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

// migrateSchema creates and updates the current persistence schema.
func migrateSchema(db *gorm.DB) error {
	legacyCatalog := db.Migrator().HasTable(&model.ApplicationCatalogItem{}) && !db.Migrator().HasColumn(&model.ApplicationCatalogItem{}, "enabled")
	legacyRemoval := db.Migrator().HasTable(&model.Server{}) && !db.Migrator().HasColumn(&model.Server{}, "k3s_removal_task_id")

	if err := db.AutoMigrate(
		&model.Cluster{}, &model.ClusterDeployment{}, &model.ClusterDeploymentLog{}, &model.CrossClusterService{}, &model.AccessCA{}, &model.AccessCertificate{}, &model.Server{}, &model.ServerSpeedTest{}, &model.Site{}, &model.Cert{}, &model.AuditLog{},
		&model.OperationLog{}, &model.User{}, &model.TemporaryLoginToken{},
		&model.SystemConfig{}, &model.RuntimeInstance{}, &model.AgentCapabilityGrant{},
		&model.AgentOperation{}, &model.AlertEvent{}, &model.AlertHistory{}, &model.AlertSuppressionRule{}, &model.AlertAutomationPolicy{},
		&model.PlatformRelease{}, &model.PlatformWebhookNonce{}, &model.PlatformEndpoint{},
		&model.Project{}, &model.Environment{}, &model.Application{}, &model.ApplicationMigration{}, &model.ApplicationMigrationEvent{},
		&model.IntegrationSession{}, &model.ApplicationEndpoint{}, &model.ApplicationDeployWebhook{}, &model.ApplicationDeployWebhookNonce{},
		&model.ApplicationDeploymentTemplate{}, &model.ApplicationCatalogItem{}, &model.ApplicationCatalogInstallation{}, &model.ApplicationCatalogInstallationComponent{}, &model.ApplicationManagedFile{},
		&model.ImageRegistry{}, &model.NodeRegistryMirror{}, &model.NodeRegistryMirrorNode{},
		&model.ManagedOCIRegistry{}, &model.RegistryProxy{}, &model.RegistryProxyRelay{}, &model.RegistryProxyNodeRoute{}, &model.ClusterDNSPolicy{},
		&model.ChartRepository{}, &model.DNSCredential{}, &model.ManagedDomain{},
		&model.OSSApplicationCredential{},
		&model.CloudConnection{}, &model.DatabaseInstance{}, &model.DatabaseBinding{}, &model.EnvironmentDatabaseBinding{}, &model.DatabaseOperation{}, &model.DatabaseOperationLog{}, &model.DatabaseOperationLock{}, &model.DatabaseReplication{}, &model.DatabaseGateway{}, &model.DatabaseGatewayTask{}, &model.DatabaseGatewayTaskLog{}, &model.MySQLCluster{}, &model.MySQLClusterTask{}, &model.MySQLClusterTaskLog{},
		&model.Release{}, &model.ReleaseOperation{}, &model.PersistentVolumeMigration{},
		&model.PersistentVolumeBackup{}, &model.HostDirectoryPVCImport{},
		&model.SystemComponentConfig{},
		&model.ObservabilityMigration{},
		&model.Product{}, &model.ProductChannel{}, &model.ProductProject{}, &model.ProductApplication{}, &model.ProductReleaseUnit{},
		&model.ProductTaskGroup{}, &model.ProductTask{}, &model.ProductVersion{}, &model.ProductVersionTask{}, &model.ProductVersionDeployment{}, &model.ProductVersionPlatformRelease{},
		&model.ProductDistribution{}, &model.ProductDistributionEvent{},
		&model.ProductWeChatConnection{}, &model.WeChatDailyMetric{},
		&model.GitHubConnection{}, &model.GitHubRegistration{}, &model.ProductGitHubRepository{},
	); err != nil {
		return err
	}
	if db.Migrator().HasTable(&model.DatabaseBinding{}) && db.Migrator().HasIndex(&model.DatabaseBinding{}, "idx_database_bindings_template_id") {
		if err := db.Migrator().DropIndex(&model.DatabaseBinding{}, "idx_database_bindings_template_id"); err != nil {
			return err
		}
	}
	if err := migrateDatabaseBindingRoles(db); err != nil {
		return err
	}
	if err := removeLegacyWeChatCredentials(db); err != nil {
		return err
	}
	if err := db.Exec("DROP INDEX IF EXISTS idx_product_version_name").Error; err != nil {
		return err
	}
	if err := migrateLegacyApplicationState(db); err != nil {
		return err
	}
	if legacyRemoval {
		// Only a final successful safe removal proves that this unbound host
		// still has a stopped installation. Never infer it from a hostname.
		if err := db.Exec(`UPDATE servers SET k3s_removal_task_id = (
			SELECT id FROM cluster_deployments WHERE server_id = servers.id
			ORDER BY id DESC LIMIT 1
		) WHERE deleted_at IS NULL AND cluster_id IS NULL AND cluster_role = '' AND k8s_node_name = ''
		AND EXISTS (SELECT 1 FROM cluster_deployments d WHERE d.id = (
			SELECT id FROM cluster_deployments WHERE server_id = servers.id ORDER BY id DESC LIMIT 1
		) AND d.operation = 'remove' AND d.status = 'success' AND d.node_stopped = 1
		AND d.node_uninstalled = 0 AND d.node_machine_id <> '')`).Error; err != nil {
			return err
		}
	}
	if legacyCatalog {
		return db.Model(&model.ApplicationCatalogItem{}).Where("1 = 1").Update("enabled", true).Error
	}
	return nil
}

// The partial index allows any number of additional connections. Existing
// templates keep their migration destination or their original single binding.
func migrateDatabaseBindingRoles(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_database_bindings_primary ON database_bindings(template_id) WHERE role = 'primary'").Error; err != nil {
			return err
		}
		if err := tx.Exec(`
   WITH candidates AS (
    SELECT b.id, b.template_id,
     CASE
      WHEN json_extract(CASE WHEN json_valid(t.spec) THEN t.spec ELSE '{}' END, '$.migration.enabled') = 1
       AND json_extract(CASE WHEN json_valid(t.spec) THEN t.spec ELSE '{}' END, '$.migration.database_prefix') = b.prefix THEN 1
      WHEN coalesce(b.migration_username, '') <> '' THEN 2
      WHEN coalesce(b.access_mode, '') IN ('', 'legacy') THEN 3
     END AS priority
    FROM database_bindings b LEFT JOIN application_deployment_templates t ON t.id = b.template_id
    WHERE b.role = '' AND NOT EXISTS (
     SELECT 1 FROM database_bindings primary_binding
     WHERE primary_binding.template_id = b.template_id AND primary_binding.role = 'primary'
    )
   ), ranked AS (
    SELECT id, row_number() OVER (PARTITION BY template_id ORDER BY priority, id) AS position
    FROM candidates WHERE priority IS NOT NULL
   )
   UPDATE database_bindings SET role = 'primary' WHERE id IN (SELECT id FROM ranked WHERE position = 1)
  `).Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE database_bindings SET role = 'additional' WHERE role = ''").Error
	})
}
