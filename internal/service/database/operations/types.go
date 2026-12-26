// Package operations implements independent, durable database capabilities.
package operations

import (
	"fmt"
	"strconv"
	"strings"
)

const DefaultImage = "container-registry.oracle.com/mysql/community-operator:26.7.0-2.3.0"

// References keep external instances separate from Operator-owned clusters.
func ParseReference(value string) (string, uint, error) {
	kind, raw, ok := strings.Cut(value, ":")
	id, err := strconv.ParseUint(raw, 10, 32)
	if !ok || err != nil || id == 0 || (kind != "instance" && kind != "cluster") || strconv.FormatUint(id, 10) != raw {
		return "", 0, fmt.Errorf("数据库资源标识无效")
	}
	return kind, uint(id), nil
}

func Reference(id uint) string { return fmt.Sprintf("instance:%d", id) }

type SwitchConnection struct {
	BindingID uint   `json:"binding_id"`
	Database  string `json:"database"`
	Username  string `json:"username"`
	Password  string `json:"password,omitempty"`
	Revision  uint   `json:"revision"`
}

type Request struct {
	BindingRole                 string             `json:"binding_role,omitempty"`
	GrantMissingPrivileges      bool               `json:"grant_missing_privileges,omitempty"`
	SyncPermissions             bool               `json:"sync_permissions,omitempty"`
	BindingID                   uint               `json:"binding_id,omitempty"`
	Name                        string             `json:"name,omitempty"`
	CheckOnly                   bool               `json:"check_only,omitempty"`
	MigrationUsername           string             `json:"migration_username,omitempty"`
	MigrationPassword           string             `json:"migration_password,omitempty"`
	UseExistingMigrationAccount bool               `json:"use_existing_migration_account,omitempty"`
	ActorID                     uint               `json:"actor_id,omitempty"`
	ApplicationID               uint               `json:"application_id,omitempty"`
	EnvironmentID               uint               `json:"environment_id,omitempty"`
	DatabaseInstanceID          uint               `json:"database_instance_id,omitempty"`
	TemplateID                  uint               `json:"template_id,omitempty"`
	TemplateRevision            uint               `json:"template_revision,omitempty"`
	Prefix                      string             `json:"prefix,omitempty"`
	AccessMode                  string             `json:"access_mode,omitempty"`
	AccessScope                 string             `json:"access_scope,omitempty"`
	Privileges                  []string           `json:"privileges,omitempty"`
	Tables                      []string           `json:"tables,omitempty"`
	TLS                         bool               `json:"tls,omitempty"`
	AllowDelete                 bool               `json:"allow_delete,omitempty"`
	DatabaseName                string             `json:"database_name,omitempty"`
	DatabaseUser                string             `json:"database_user,omitempty"`
	DatabasePassword            string             `json:"database_password,omitempty"`
	UseExistingDatabase         bool               `json:"use_existing_database,omitempty"`
	UseExistingAccount          bool               `json:"use_existing_account,omitempty"`
	CPULimit                    string             `json:"cpu_limit,omitempty"`
	MemoryLimit                 string             `json:"memory_limit,omitempty"`
	Kind                        string             `json:"kind"`
	Source                      string             `json:"source"`
	Target                      string             `json:"target"`
	ClusterID                   uint               `json:"cluster_id"`
	NodeName                    string             `json:"node_name"`
	Schemas                     []string           `json:"schemas,omitempty"`
	WritesStopped               bool               `json:"writes_stopped"`
	StorageSize                 string             `json:"storage_size,omitempty"`
	StorageClass                string             `json:"storage_class,omitempty"`
	Image                       string             `json:"image,omitempty"`
	ReplicationUser             string             `json:"replication_user,omitempty"`
	ReplicationPassword         string             `json:"replication_password,omitempty"`
	Connections                 []SwitchConnection `json:"connections,omitempty"`
}

type endpoint struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
}

type jobInput struct {
	Kind                string             `json:"kind"`
	Source              *endpoint          `json:"source,omitempty"`
	Target              *endpoint          `json:"target,omitempty"`
	Schemas             []string           `json:"schemas,omitempty"`
	ReplicationUser     string             `json:"replication_user,omitempty"`
	ReplicationPassword string             `json:"replication_password,omitempty"`
	Channel             string             `json:"channel"`
	Connections         []SwitchConnection `json:"connections,omitempty"`
	Provision           *provisionInput    `json:"provision,omitempty"`
	Provisions          []provisionInput   `json:"provisions,omitempty"`
}

type provisionInput struct {
	BindingRole                 string   `json:"binding_role,omitempty"`
	GrantMissingPrivileges      bool     `json:"grant_missing_privileges,omitempty"`
	SyncPermissions             bool     `json:"sync_permissions,omitempty"`
	BindingID                   uint     `json:"binding_id,omitempty"`
	Name                        string   `json:"name,omitempty"`
	CheckOnly                   bool     `json:"check_only,omitempty"`
	CheckMigrationPrivileges    bool     `json:"check_migration_privileges,omitempty"`
	ApplicationID               uint     `json:"application_id"`
	TemplateID                  uint     `json:"template_id"`
	Prefix                      string   `json:"prefix"`
	AccessMode                  string   `json:"access_mode"`
	AccessScope                 string   `json:"access_scope,omitempty"`
	Privileges                  []string `json:"privileges,omitempty"`
	Tables                      []string `json:"tables,omitempty"`
	TLS                         bool     `json:"tls,omitempty"`
	AllowDelete                 bool     `json:"allow_delete,omitempty"`
	DatabaseName                string   `json:"database_name"`
	Username                    string   `json:"username"`
	Password                    string   `json:"password"`
	UseExistingDatabase         bool     `json:"use_existing_database"`
	RequireExistingDatabase     bool     `json:"require_existing_database,omitempty"`
	UseExistingAccount          bool     `json:"use_existing_account,omitempty"`
	MigrationUsername           string   `json:"migration_username,omitempty"`
	MigrationPassword           string   `json:"migration_password,omitempty"`
	UseExistingMigrationAccount bool     `json:"use_existing_migration_account,omitempty"`
	ResumePartial               bool     `json:"resume_partial,omitempty"`
	AppHost                     string   `json:"app_host"`
	AppPort                     int      `json:"app_port"`
}

func Phases(kind string) []string {
	switch kind {
	case "resize":
		return []string{"更新资源上限与内存参数", "等待 MySQL 重启就绪"}
	case "deploy":
		return []string{"提交独立 MySQL 工作负载", "等待 MySQL 就绪"}
	case "inspect":
		return []string{"验证管理连接并读取数据库清单"}
	case "migrate":
		return []string{"检查源库与目标空库", "导出一致性快照", "导入所选数据库", "核对数据库对象"}
	case "replicate":
		return []string{"检查 GTID、空库与复制条件", "导出完整业务快照", "初始化目标与 GTID", "建立只读复制", "验证复制线程"}
	case "detach":
		return []string{"解除指定复制通道（保留只读与数据）"}
	case "replication_check":
		return []string{"检查复制线程与延迟"}
	case "replication_discover":
		return []string{"读取已有通道并核对源实例身份，登记复制关系"}
	case "switch":
		return []string{"验证目标业务连接", "更新所选上线模板（待发布生效）"}
	case "provision":
		return []string{"检查或创建数据库和账号", "注入应用模板配置"}
	}
	return nil
}
