# Project archive

## ADDED Requirements

### Requirement: Archive requires stopped applications

The platform SHALL prevent archiving a project while any deployed application has not been uninstalled.

#### Scenario: Running application blocks archive

- **WHEN** the owner previews or requests project archive while an application with release history or endpoints is not uninstalled
- **THEN** the preview lists a blocker and the archive request is rejected with 409

#### Scenario: Archive after uninstall

- **WHEN** all deployed applications are uninstalled and the owner confirms archive with retained data
- **THEN** the project's product workspace moves to the archived stage with an archive timestamp
- **AND** project metadata, release history and application bindings remain available

### Requirement: Optional archive data cleanup

The platform SHALL keep data volumes by default and require explicit confirmation to clean managed volumes during archive.

#### Scenario: Confirmed cleanup

- **WHEN** the owner enables cleanup, confirms it, and the relevant clusters are available
- **THEN** listed managed data PVCs are deleted before the project is archived
- **AND** external databases and manually created PVCs remain untouched

#### Scenario: Cleanup unavailable

- **WHEN** cleanup is requested but an environment's cluster cannot be reached
- **THEN** the archive request is rejected instead of silently skipping cleanup

### Requirement: Archived project is read-only for deployments

#### Scenario: Block deployment changes

- **WHEN** a project is archived
- **THEN** release creation, retries, rollbacks, restarts, migrations and auto-deploy webhooks are rejected until the project stage is restored

#### Scenario: Hide archived projects from deployment selectors

- **WHEN** the owner opens the application deployment project selector
- **THEN** archived projects are not returned by the default project list
- **AND** project environment management can explicitly request archived projects when needed
