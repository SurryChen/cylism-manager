# Application uninstall

## ADDED Requirements

### Requirement: Preview uninstall impact

The platform SHALL provide an application uninstall preview before mutating the cluster.

#### Scenario: List managed resources and data volumes

- **WHEN** the owner requests the uninstall preview for a deployed application
- **THEN** the response lists the managed workload, Service, Ingress, ConfigMap, Secret and Certificate resources that will be deleted
- **AND** lists managed data PVCs referenced by templates, release history or workloads separately

#### Scenario: Block unsafe uninstall

- **WHEN** the application has an in-progress release, migration or database operation
- **THEN** the preview reports blockers and the uninstall request is rejected with 409

### Requirement: Uninstall application resources

The platform SHALL stop and remove only platform-managed resources belonging to the application.

#### Scenario: Retain data by default

- **WHEN** the owner confirms uninstall without data cleanup
- **THEN** managed application resources are deleted
- **AND** PVCs, templates, release history, endpoints and database bindings are retained
- **AND** the application records `uninstalled_at` and appears as uninstalled

#### Scenario: Opt-in data cleanup

- **WHEN** the owner requests data cleanup without explicit confirmation
- **THEN** the request is rejected with 400
- **WHEN** the owner confirms data cleanup
- **THEN** listed managed PVCs are deleted and external or shared resources remain

#### Scenario: Redeploy after uninstall

- **WHEN** a new release is created for an uninstalled application in an active project
- **THEN** `uninstalled_at` is cleared and the application can run again
