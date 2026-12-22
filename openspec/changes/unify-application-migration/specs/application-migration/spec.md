## ADDED Requirements

### Requirement: Unified application migration entry
The system SHALL expose a single "迁移应用" entry on an application. The owner SHALL be able to select any owned, non-archived target project and a target environment of that project that is bound to the same cluster and uses a different namespace. Creating or selecting a target SHALL NOT require changing the application's project ownership first.

#### Scenario: Move to another project in one task
- **WHEN** the owner selects a target environment in another project and confirms migration
- **THEN** the migration task records source and target project, environment, cluster and namespace
- **AND** no intermediate management-only transfer is required or displayed

#### Scenario: Reject an invalid target
- **WHEN** the target environment belongs to another cluster, uses the source namespace, is not bound to a cluster, or already contains an application with the same name
- **THEN** preflight reports a structured blocker with a remediation message
- **AND** no migration task or target Kubernetes resource is created

### Requirement: Preflight and impact preview
Before a migration task is created, the system SHALL perform a read-only preflight and return blockers, warnings, target details, current release, eligible modes, resources to copy, domain impact, and assets preserved unchanged. Task creation SHALL reject a stale preflight snapshot.

#### Scenario: Blocked preflight
- **WHEN** the application has an active release or migration, the target project lacks authorization for a required image registry, a referenced resource is missing, or a managed domain is shared with another application or environment
- **THEN** preflight lists the exact blocking item
- **AND** creation does not proceed

#### Scenario: Preview preserved configuration
- **WHEN** preflight succeeds
- **THEN** the result states that application ID, release history, deployment templates, template secret values, managed files, database bindings, endpoints and deploy webhook remain attached to the same application

### Requirement: Automatic target preparation
During the preparing phase, the system SHALL create or synchronize the target namespace resources without stopping or changing the source workload: copy referenced ConfigMaps and Secrets (including projected volume sources and image pull secrets), prepare managed TLS certificates and wait until Ready, and create target workload and Service objects with migration markers and target project/environment labels. Missing, conflicting or unsupported resources SHALL block or fail with an actionable message.

#### Scenario: Copy runtime configuration
- **WHEN** preparation succeeds for an eligible application
- **THEN** ConfigMaps, Secrets, image pull secrets and referenced certificate sources exist in the target namespace with equivalent type and data
- **AND** the target workload has zero running replicas before the start action
- **AND** the source remains available

#### Scenario: Unsupportable resource
- **WHEN** a projected or referenced ConfigMap/Secret is missing, or a source Secret type is unsupported
- **THEN** the task fails or preflight blocks with the resource name and reason
- **AND** partial target objects created with the task marker can be cancelled and cleaned

### Requirement: Unified maintenance and parallel execution modes
The system SHALL run maintenance-window and parallel-verification migrations through one task state machine. Both modes SHALL share preflight, resource preparation, certificate readiness, route switching, verification, adoption and cleanup. Maintenance mode SHALL stop the source before starting the target and SHALL support local volume claims when the source node SSH is available. Parallel mode SHALL be offered only when the source satisfies defined stateless Deployment prerequisites and the owner confirms concurrent execution is safe.

#### Scenario: Maintenance migration
- **WHEN** the owner starts a maintenance-window migration
- **THEN** the source workload is scaled to zero before the target workload starts
- **AND** the task waits for target Pods Ready and Service endpoints before switching routes

#### Scenario: Parallel migration
- **WHEN** the application has a single-container Deployment with ReadinessProbe, ordinary ClusterIP Service and no PVC/HostPort/privileged configuration
- **THEN** preflight offers parallel verification
- **AND** preparation copies configuration without stopping the source
- **AND** the target is verified and routes are switched before explicit adoption

#### Scenario: Ineligible parallel mode
- **WHEN** the source uses a StatefulSet, local volumes, host ports, multiple containers or has no readiness probe
- **THEN** preflight does not offer parallel mode
- **AND** maintenance mode remains available with any remaining blockers

### Requirement: Verification and explicit adoption
The system SHALL require target readiness, Service endpoints, matching image digest and a Ready TLS certificate before switching routes. Adoption SHALL require explicit confirmation after cutover and SHALL update the application's runtime project, environment and managed domain ownership in one database transaction, recording operator, time, source, target and version.

#### Scenario: Adopt after verification
- **WHEN** the task is routed and the owner confirms adoption
- **THEN** source replicas are zero in both modes
- **AND** application.project_id and application.environment_id become the target project and environment
- **AND** managed domains move to the target environment and target namespace
- **AND** the application ID, release history, templates, database bindings, endpoints and webhook secret remain unchanged
- **AND** the application appears only in the target project workspace after adoption

#### Scenario: Stale or failed adoption
- **WHEN** the source or target resources changed after cutover, target is no longer ready, or the conditional database update affects no row
- **THEN** adoption fails without leaving the application owned by the wrong project
- **AND** the task remains routed so the owner can retry or restore the source route

### Requirement: Cancel, restore and failure recovery
The system SHALL persist each phase checkpoint and failure detail. Cancel SHALL be allowed before the source is stopped and SHALL clean only target resources created for that task. Restore SHALL be allowed when the target cannot have written data; once the target may have written data, the system SHALL require explicit continuation or manual recovery.

#### Scenario: Cancel during preparation
- **WHEN** the owner cancels while the task is preparing or prepared
- **THEN** target objects annotated with the task marker are removed
- **AND** the source workload and routes are unchanged

#### Scenario: Fail while starting without local volumes
- **WHEN** starting the target fails before routes are switched and the application has no migrated local volume claims
- **THEN** the owner can restore the source workload to its previous replicas
- **AND** the task records the checkpoint and failure reason

#### Scenario: Failure after target may have written data
- **WHEN** the target has started with migrated local volumes or after route cutover
- **THEN** restore is not offered as an automatic rollback
- **AND** the UI explains the data risk and available recovery actions

### Requirement: Publish and mutation concurrency
The system SHALL enforce at most one active migration per application in the database. While a migration is active, manual releases, deploy webhook callbacks, retries, rollbacks, restarts and workload-kind changes SHALL be rejected with HTTP 409 and a migration-active error code. The deploy webhook SHALL perform this check before consuming its nonce.

#### Scenario: Automatic release during migration
- **WHEN** a signed automatic deploy request arrives while a migration is active
- **THEN** the endpoint returns 409 with the migration-active error
- **AND** the request nonce remains unused so a freshly signed retry can succeed later
- **AND** after migration the same callback URL creates a release in the target environment

#### Scenario: Concurrent creation
- **WHEN** a release creation and a migration creation race for the same application
- **THEN** the database transaction allows exactly one of them

### Requirement: Migration history and safe cleanup
The system SHALL retain migration history with operator, timestamps, source/target, release, version, mode, preflight snapshot, result and cleanup status. After adoption, the system SHALL list legacy source resources and support preview and confirmation before cleanup.

#### Scenario: Preview cleanup
- **WHEN** the owner opens cleanup for an adopted migration
- **THEN** the system lists each candidate resource and whether it will be deleted or skipped
- **AND** resources whose UID changed, are not Manager-owned, or are still referenced by another workload, domain or application are skipped

#### Scenario: Cleanup never removes shared infrastructure
- **WHEN** cleanup is confirmed
- **THEN** only recorded, verified application resources in the source namespace are deleted
- **AND** the source namespace itself is never deleted

#### Scenario: Reverse migration
- **WHEN** the owner migrates the application back to its previous environment after adoption
- **THEN** the same migration entry and state machine are used
- **AND** if the old resources were already cleaned the target resources are rebuilt from the current environment

### Requirement: Legacy migration compatibility
Active checkpoints created by the old namespace-move or copy-environment implementation SHALL remain viewable, resumable or cancellable during the compatibility window. New migrations SHALL NOT be created in the legacy format.

#### Scenario: Owner resumes a legacy task
- **WHEN** an active legacy task exists
- **THEN** the application blocks new releases and new migrations until it is finished or cancelled
- **AND** the owner can continue or cancel it from the unified migration view
