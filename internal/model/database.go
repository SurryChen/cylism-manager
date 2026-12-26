package model

import (
	"fmt"
	"strings"
	"time"
)

// DatabaseInstance describes either a MySQL service deployed by the platform
// or an existing MySQL endpoint. External endpoints may be registered before
// business credentials are configured. Credentials are never serialized to clients.
type DatabaseInstance struct {
	Metadata          *DatabaseMetadata `gorm:"type:text;serializer:json" json:"metadata,omitempty"`
	CloudConnectionID uint              `json:"cloud_connection_id,omitempty"`
	CloudRegion       string            `gorm:"size:64" json:"cloud_region,omitempty"`
	CloudInstanceID   string            `gorm:"size:128" json:"cloud_instance_id,omitempty"`
	ConnectionMode    string            `gorm:"size:16;not null;default:direct" json:"connection_mode"`
	PrivateGateway    *DatabaseGateway  `gorm:"-" json:"private_gateway,omitempty"`
	ID                uint              `gorm:"primaryKey" json:"id"`
	Name              string            `gorm:"size:128;uniqueIndex;not null" json:"name"`
	Mode              string            `gorm:"size:16;not null" json:"mode"`
	ClusterID         uint              `gorm:"index" json:"cluster_id"`
	Namespace         string            `gorm:"size:63" json:"namespace"`
	ResourceName      string            `gorm:"size:63" json:"resource_name"`
	Host              string            `gorm:"size:255;not null" json:"host"`
	Port              int               `gorm:"not null;default:3306" json:"port"`
	DatabaseName      string            `gorm:"size:64;not null" json:"database_name"`
	Username          string            `gorm:"size:64;not null" json:"username"`
	EncryptedPassword string            `gorm:"type:text;not null" json:"-"`
	AdminUsername     string            `gorm:"size:64" json:"admin_username,omitempty"`
	EncryptedAdmin    string            `gorm:"type:text" json:"-"`
	NodeName          string            `gorm:"size:253" json:"node_name,omitempty"`
	CPULimit          string            `gorm:"size:32" json:"cpu_limit,omitempty"`
	MemoryLimit       string            `gorm:"size:32" json:"memory_limit,omitempty"`
	EncryptedRoot     string            `gorm:"type:text" json:"-"`
	StorageSize       string            `gorm:"size:32" json:"storage_size,omitempty"`
	StorageClass      string            `gorm:"size:128" json:"storage_class,omitempty"`
	Image             string            `gorm:"size:255" json:"image,omitempty"`
	Status            string            `gorm:"size:32;not null" json:"status"`
	LastError         string            `gorm:"type:text" json:"last_error,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

// DatabaseMetadata is a persisted observation, not a claim of current liveness.
type DatabaseMetadata struct {
	Version    string    `json:"version"`
	ServerUUID string    `json:"server_uuid,omitempty"`
	Schemas    []string  `json:"schemas"`
	ReadOnly   bool      `json:"read_only"`
	CheckedAt  time.Time `json:"checked_at"`
}

const (
	DatabaseBindingPrimary    = "primary"
	DatabaseBindingAdditional = "additional"
)

const (
	DatabasePrivilegeSelect = "SELECT"
	DatabasePrivilegeInsert = "INSERT"
	DatabasePrivilegeUpdate = "UPDATE"
	DatabasePrivilegeDelete = "DELETE"
)

const (
	DatabaseAccessScopeDatabase = "database"
	DatabaseAccessScopeTables   = "tables"
)

var databaseRuntimePrivilegeOrder = []string{
	DatabasePrivilegeSelect,
	DatabasePrivilegeInsert,
	DatabasePrivilegeUpdate,
	DatabasePrivilegeDelete,
}

// NormalizeDatabasePrivileges validates the runtime DML privilege set and
// returns it in stable order. DDL privileges belong to the migration account.
func NormalizeDatabasePrivileges(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("请至少选择一项数据库操作权限")
	}
	selected := make(map[string]bool, len(values))
	for _, raw := range values {
		value := strings.ToUpper(strings.TrimSpace(raw))
		valid := false
		for _, candidate := range databaseRuntimePrivilegeOrder {
			if value == candidate {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("数据库操作权限无效；仅支持查询、新增、更新和删除")
		}
		selected[value] = true
	}
	normalized := make([]string, 0, len(selected))
	for _, privilege := range databaseRuntimePrivilegeOrder {
		if selected[privilege] {
			normalized = append(normalized, privilege)
		}
	}
	return normalized, nil
}

// RuntimePrivilegesFromLegacy maps the previous access_mode + allow_delete
// representation to an explicit privilege set.
func RuntimePrivilegesFromLegacy(accessMode string, allowDelete bool) ([]string, error) {
	switch accessMode {
	case "read_only":
		if allowDelete {
			return nil, fmt.Errorf("只读连接不能授予删除权限")
		}
		return []string{DatabasePrivilegeSelect}, nil
	case "read_write":
		privileges := []string{DatabasePrivilegeSelect, DatabasePrivilegeInsert, DatabasePrivilegeUpdate}
		if allowDelete {
			privileges = append(privileges, DatabasePrivilegeDelete)
		}
		return privileges, nil
	case "":
		if allowDelete {
			return nil, fmt.Errorf("请明确选择运行权限")
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("数据库权限模式无效")
	}
}

// AccessModeForDatabasePrivileges keeps legacy fields and older clients
// meaningful while privileges remain the source of truth.
func AccessModeForDatabasePrivileges(privileges []string) (string, bool) {
	normalized, err := NormalizeDatabasePrivileges(privileges)
	if err != nil {
		return "", false
	}
	contains := func(target string) bool {
		for _, privilege := range normalized {
			if privilege == target {
				return true
			}
		}
		return false
	}
	if len(normalized) == 1 && normalized[0] == DatabasePrivilegeSelect {
		return "read_only", false
	}
	allowDelete := contains(DatabasePrivilegeDelete)
	if len(normalized) == 3 && contains(DatabasePrivilegeSelect) && contains(DatabasePrivilegeInsert) && contains(DatabasePrivilegeUpdate) {
		return "read_write", false
	}
	if len(normalized) == 4 {
		return "read_write", true
	}
	return "custom", allowDelete
}

// DatabaseBindingPrivileges returns the effective runtime privilege set.
func DatabaseBindingPrivileges(binding DatabaseBinding) []string {
	if len(binding.Privileges) > 0 {
		if normalized, err := NormalizeDatabasePrivileges(binding.Privileges); err == nil {
			return normalized
		}
		return nil
	}
	privileges, err := RuntimePrivilegesFromLegacy(binding.AccessMode, binding.AllowDelete)
	if err != nil {
		return nil
	}
	return privileges
}

// DatabaseBindingAccessScope returns the explicit or inferred grant scope.
func DatabaseBindingAccessScope(binding DatabaseBinding) string {
	if binding.AccessScope == DatabaseAccessScopeDatabase || binding.AccessScope == DatabaseAccessScopeTables {
		return binding.AccessScope
	}
	if len(binding.Tables) > 0 {
		return DatabaseAccessScopeTables
	}
	if len(DatabaseBindingPrivileges(binding)) > 0 {
		return DatabaseAccessScopeDatabase
	}
	return ""
}

func HasDatabaseRuntimePrivileges(binding DatabaseBinding) bool {
	return len(DatabaseBindingPrivileges(binding)) > 0
}

type DatabaseBinding struct {
	Role                       string     `gorm:"size:16;not null;default:''" json:"role"`
	ID                         uint       `gorm:"primaryKey" json:"id"`
	InstanceID                 uint       `gorm:"index;not null" json:"instance_id"`
	TemplateID                 uint       `gorm:"uniqueIndex:idx_database_bindings_template_prefix;not null" json:"template_id"`
	ApplicationID              uint       `gorm:"index;not null" json:"application_id"`
	DatabaseName               string     `gorm:"size:64" json:"database_name,omitempty"`
	Username                   string     `gorm:"size:64" json:"username,omitempty"`
	Prefix                     string     `gorm:"size:32;uniqueIndex:idx_database_bindings_template_prefix;not null" json:"prefix"`
	AccessMode                 string     `gorm:"size:16;not null;default:legacy" json:"access_mode"`
	AccessScope                string     `gorm:"size:16;not null;default:''" json:"access_scope,omitempty"`
	Privileges                 []string   `gorm:"type:text;serializer:json" json:"privileges,omitempty"`
	Tables                     []string   `gorm:"type:text;serializer:json" json:"tables,omitempty"`
	TLS                        bool       `json:"tls,omitempty"`
	AllowDelete                bool       `json:"allow_delete,omitempty"`
	Name                       string     `gorm:"size:128" json:"name,omitempty"`
	EncryptedMigrationPassword string     `gorm:"type:text" json:"-"`
	CheckedAt                  *time.Time `json:"checked_at,omitempty"`
	CheckResult                string     `json:"check_result,omitempty"`
	MigrationUsername          string     `gorm:"size:64" json:"migration_username,omitempty"`
	CreatedAt                  time.Time  `json:"created_at"`
	UpdatedAt                  time.Time  `json:"updated_at"`
}

type EnvironmentDatabaseBinding struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	EnvironmentID uint      `gorm:"uniqueIndex;not null" json:"environment_id"`
	InstanceID    uint      `gorm:"index;not null" json:"instance_id"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// MySQLCluster is a logical InnoDB Cluster managed by MySQL Operator.
// Node selections constrain placement; the primary role can move after failover.
type MySQLCluster struct {
	ID                    uint      `gorm:"primaryKey" json:"id"`
	Name                  string    `gorm:"size:128;uniqueIndex;not null" json:"name"`
	ClusterID             uint      `gorm:"index;not null" json:"cluster_id"`
	Namespace             string    `gorm:"size:63;not null" json:"namespace"`
	ResourceName          string    `gorm:"size:63" json:"resource_name"`
	DatabaseNodes         []string  `gorm:"type:text;serializer:json" json:"database_nodes"`
	DatabaseInstances     int       `json:"database_instances"`
	RouterNodes           []string  `gorm:"type:text;serializer:json" json:"router_nodes"`
	RouterInstances       *int      `json:"router_instances"`
	PreferredPrimaryNode  string    `gorm:"size:253" json:"preferred_primary_node"`
	PrimaryConfigured     bool      `gorm:"not null;default:false" json:"primary_configured"`
	StorageSize           string    `gorm:"size:32" json:"storage_size"`
	StorageClass          string    `gorm:"size:128" json:"storage_class"`
	MyCNF                 string    `gorm:"type:text" json:"mycnf"`
	CPULimit              string    `gorm:"size:32" json:"cpu_limit"`
	MemoryLimit           string    `gorm:"size:32" json:"memory_limit"`
	ConfigRestartRequired bool      `gorm:"not null;default:false" json:"config_restart_required"`
	EncryptedRoot         string    `gorm:"type:text" json:"-"`
	Status                string    `gorm:"size:32;not null" json:"status"`
	LastError             string    `gorm:"type:text" json:"last_error,omitempty"`
	OnlineInstances       int       `json:"online_instances"`
	RouterReady           int       `json:"router_ready"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// MySQLClusterTask records a deployment attempt independently of the API process.
type MySQLClusterTask struct {
	DeleteClaims  bool      `gorm:"not null;default:false" json:"delete_claims"`
	DeleteSecrets bool      `gorm:"not null;default:false" json:"delete_secrets"`
	ID            uint      `gorm:"primaryKey" json:"id"`
	ClusterID     uint      `gorm:"index;not null" json:"cluster_id"`
	Kind          string    `gorm:"size:32;not null;default:deploy" json:"kind"`
	Status        string    `gorm:"size:16;not null" json:"status"`
	LastProgress  string    `gorm:"type:text" json:"last_progress,omitempty"`
	LastWarning   string    `gorm:"type:text" json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type MySQLClusterTaskLog struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	TaskID    uint      `gorm:"index;not null" json:"task_id"`
	Message   string    `gorm:"type:text;not null" json:"message"`
	CreatedAt time.Time `json:"created_at"`
}
