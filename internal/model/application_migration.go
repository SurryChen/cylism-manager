package model

import (
	"errors"
	"time"
)

const (
	NamespaceMovePreparing = "preparing"
	NamespaceMovePrepared  = "prepared"
	NamespaceMoveStopping  = "stopping"
	NamespaceMoveStarting  = "starting"
	NamespaceMoveSwitching = "switching"
	NamespaceMoveRouted    = "routed"
	NamespaceMoveRestoring = "restoring"
	NamespaceMoveCanceling = "canceling"
)

const (
	MigrationStatusActive    = "active"
	MigrationStatusCompleted = "completed"
	MigrationStatusCanceled  = "canceled"
	MigrationStatusFailed    = "failed"

	MigrationModeMaintenance = "maintenance"
	MigrationModeParallel    = "parallel"

	MigrationCleanupPending = ""
	MigrationCleanupDone    = "completed"
	MigrationCleanupFailed  = "failed"
)

var (
	ErrApplicationNamespaceMaintenanceActive = errors.New("应用正在迁移运行环境，请先完成或取消迁移")
	ErrApplicationNamespaceMoveChanged       = errors.New("应用、环境或正在运行的版本已变更，请重新检查迁移")
	ErrApplicationMigrationInvalid           = errors.New("当前迁移阶段不支持此操作")
	ErrApplicationMigrationConflict          = errors.New("迁移状态已变更，请刷新后重试")
	ErrApplicationMigrationTarget            = errors.New("目标项目或环境不可用于迁移")
)

// ApplicationMigration is both the active checkpoint and the permanent
// migration history. ActiveApplicationID is non-nil only while the task is
// active so SQLite's unique index permits any number of historical rows.
type ApplicationMigration struct {
	ID                  uint       `gorm:"primaryKey" json:"id"`
	ApplicationID       uint       `gorm:"index;not null" json:"application_id"`
	ActiveApplicationID *uint      `gorm:"uniqueIndex" json:"-"`
	SourceProjectID     uint       `json:"source_project_id"`
	SourceEnvironmentID uint       `json:"source_environment_id"`
	SourceClusterID     uint       `json:"source_cluster_id"`
	SourceNamespace     string     `gorm:"size:128" json:"source_namespace"`
	TargetProjectID     uint       `gorm:"index" json:"target_project_id"`
	TargetEnvironmentID uint       `gorm:"index" json:"target_environment_id"`
	TargetClusterID     uint       `json:"target_cluster_id"`
	TargetNamespace     string     `gorm:"size:128" json:"target_namespace"`
	ReleaseID           uint       `json:"release_id"`
	Version             string     `gorm:"size:128" json:"version"`
	Image               string     `gorm:"size:512" json:"image"`
	Mode                string     `gorm:"size:16;not null;default:maintenance" json:"mode"`
	Phase               string     `gorm:"size:32;not null" json:"phase"`
	Status              string     `gorm:"size:16;not null;index" json:"status"`
	Revision            uint       `gorm:"not null;default:1" json:"revision"`
	Plan                string     `gorm:"type:text;not null" json:"-"`
	Preflight           string     `gorm:"type:text" json:"-"`
	Detail              string     `gorm:"type:text" json:"detail,omitempty"`
	SourceResources     string     `gorm:"type:text" json:"-"`
	CleanupStatus       string     `gorm:"size:16;not null;default:''" json:"cleanup_status,omitempty"`
	CleanupDetail       string     `gorm:"type:text" json:"cleanup_detail,omitempty"`
	OwnerID             uint       `gorm:"not null" json:"owner_id"`
	StartedAt           *time.Time `json:"started_at,omitempty"`
	CompletedAt         *time.Time `json:"completed_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type MigrationBlocker struct {
	Code    string `json:"code"`
	Scope   string `json:"scope,omitempty"`
	Message string `json:"message"`
}

type MigrationModeOption struct {
	Eligible bool     `json:"eligible"`
	Reasons  []string `json:"reasons,omitempty"`
}

type MigrationResourceIdentity struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	UID       string `json:"uid"`
}

type MigrationCleanupItem struct {
	MigrationResourceIdentity
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

type MigrationCleanupPreview struct {
	MigrationID uint                   `json:"migration_id"`
	Items       []MigrationCleanupItem `json:"items"`
	Deletable   int                    `json:"deletable"`
	Skipped     int                    `json:"skipped"`
}

type ApplicationMigrationEvent struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	MigrationID uint      `gorm:"index;not null" json:"migration_id"`
	Phase       string    `gorm:"size:32" json:"phase,omitempty"`
	Level       string    `gorm:"size:16;not null;default:info" json:"level"`
	Message     string    `gorm:"type:text;not null" json:"message"`
	CreatedAt   time.Time `json:"created_at"`
}

func MigrationPhaseLabel(phase string) string {
	switch phase {
	case NamespaceMovePreparing:
		return "预配目标环境"
	case NamespaceMovePrepared:
		return "目标环境已预配"
	case NamespaceMoveStopping:
		return "停止源实例"
	case NamespaceMoveStarting:
		return "启动目标实例"
	case NamespaceMoveSwitching:
		return "切换入口"
	case NamespaceMoveRouted:
		return "入口已切换，等待接管"
	case NamespaceMoveRestoring:
		return "恢复源实例"
	case NamespaceMoveCanceling:
		return "取消并清理目标资源"
	default:
		return phase
	}
}

// ApplicationMigrationCreate is the validated input for starting a migration.
type ApplicationMigrationCreate struct {
	ApplicationID       uint
	OwnerID             uint
	TargetEnvironmentID uint
	ReleaseID           uint
	Mode                string
	Plan                string
	Preflight           string
	SourceResources     string
	Image               string
	Version             string
}

// MigrationPreflight is the persisted, structured impact preview.
type MigrationPreflight struct {
	Token            string                         `json:"token"`
	Source           MigrationEndpointPreview       `json:"source"`
	Target           MigrationEndpointPreview       `json:"target"`
	ReleaseID        uint                           `json:"release_id"`
	Version          string                         `json:"version"`
	Image            string                         `json:"image"`
	Modes            map[string]MigrationModeOption `json:"modes"`
	ConfigMaps       []string                       `json:"config_maps"`
	Secrets          []string                       `json:"secrets"`
	Claims           []string                       `json:"claims"`
	Routes           []string                       `json:"routes"`
	Domains          []string                       `json:"domains"`
	Preserved        []string                       `json:"preserved"`
	Blockers         []MigrationBlocker             `json:"blockers"`
	Warnings         []MigrationBlocker             `json:"warnings"`
	ManualNotes      []string                       `json:"manual_notes,omitempty"`
	Node             string                         `json:"node,omitempty"`
	ManualValidation bool                           `json:"manual_validation"`
	GeneratedAt      time.Time                      `json:"generated_at"`
}

type MigrationEndpointPreview struct {
	ProjectID       uint   `json:"project_id"`
	ProjectName     string `json:"project_name,omitempty"`
	EnvironmentID   uint   `json:"environment_id"`
	EnvironmentName string `json:"environment_name,omitempty"`
	ClusterID       uint   `json:"cluster_id"`
	Namespace       string `json:"namespace"`
}
