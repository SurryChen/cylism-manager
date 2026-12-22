## ADDED Requirements

### Requirement: Runtime project is the only application ownership
An application SHALL belong to the project of its current runtime environment. The system SHALL store application project and environment consistently, SHALL NOT maintain a separate management project, and SHALL scope workspace, project deletion, product-version deployment links, releases and webhook callbacks by the runtime project.

#### Scenario: Application listing after migration
- **WHEN** an application's migration is adopted by a target project and environment
- **THEN** the source project workspace no longer lists the application
- **AND** the target project workspace lists the application in the target environment and namespace
- **AND** the workspace exposes no "transferred" application or environment view

#### Scenario: Existing management-only transfer data
- **WHEN** the database is upgraded from a version containing applications with management_project_id set
- **THEN** the field is cleared without changing project_id, environment_id, namespace or Kubernetes resources
- **AND** those applications return to their actual runtime project in the UI

### Requirement: Removal of separate project transfer and configuration copy entries
The system SHALL NOT expose "迁移到其他项目" or "从其他环境复制应用" as application migration capabilities. Their API routes, dialogs and workspace actions SHALL be removed, and old environment-copy functionality SHALL be removed after active legacy tasks are drained.

#### Scenario: Only one migration action is offered
- **WHEN** an owner opens application details or the application actions menu
- **THEN** only "迁移应用" is offered as the migration operation
- **AND** no action changes project ownership without moving the runtime environment

#### Scenario: Legacy copy endpoints are removed
- **WHEN** a client calls the removed project-transfer or application-copy endpoints after the compatibility window
- **THEN** the request fails as an unknown route
- **AND** no application record or template is created or modified

### Requirement: Runtime location is visible
The application detail and workspace SHALL display the actual running project, environment, cluster and namespace, and SHALL show an active migration phase badge until adoption or cancellation.

#### Scenario: Viewing a running application
- **WHEN** an owner opens application details
- **THEN** the page shows the application's current project, environment and namespace derived from its runtime environment
- **AND** during an active migration it shows the migration phase and keeps release actions disabled
