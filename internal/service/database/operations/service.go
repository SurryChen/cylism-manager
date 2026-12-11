package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/cylism/cylism-manager/internal/k8s"
	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/security"
	"github.com/cylism/cylism-manager/internal/service/database"
	"github.com/cylism/cylism-manager/internal/service/database/gateway"
	"github.com/cylism/cylism-manager/internal/store"
	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type ClientFactory func(context.Context, uint) (*k8s.Client, error)
type Service struct {
	store  *store.Store
	key    []byte
	client ClientFactory
	mu     sync.Mutex
	// Phase executor is replaceable in tests; production observes durable Jobs.
	execute func(context.Context, *model.DatabaseOperation, Request) (bool, string, error)
	cleanup func(context.Context, *model.DatabaseOperation) error
	settle  func(context.Context, *model.DatabaseOperation) (bool, error)
	query   func(context.Context, *k8s.Client, string, string, *endpoint, string) ([]map[string]string, error)
}

func New(s *store.Store, key []byte, client ClientFactory) *Service {
	service := &Service{store: s, key: append([]byte(nil), key...), client: client}
	service.execute = service.executePhase
	service.cleanup = service.cleanupJobs
	service.settle = service.settleReplication
	service.query = queryMySQLPod
	return service
}

var identifier = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,63}$`)
var systemSchemas = map[string]bool{"mysql": true, "sys": true, "information_schema": true, "performance_schema": true}

func AssertUnlocked(tx *gorm.DB, refs ...string) error {
	var n int64
	if err := tx.Model(&model.DatabaseOperationLock{}).Where("resource IN ?", refs).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("资源仍被数据库任务占用，请先完成或终止任务")
	}
	return nil
}

func AssertNoReplication(tx *gorm.DB, ref string) error {
	var n int64
	if err := tx.Model(&model.DatabaseReplication{}).Where("source = ? OR target = ?", ref, ref).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("实例存在复制关系，请先解除复制")
	}
	return nil
}

func (s *Service) Queue(ctx context.Context, req Request) (*model.DatabaseOperation, error) {
	if len(Phases(req.Kind)) == 0 || (req.Kind == "deploy" || req.Kind == "resize") {
		return nil, fmt.Errorf("数据库操作类型无效")
	}
	if len(s.key) != 32 {
		return nil, fmt.Errorf("平台加密密钥未配置")
	}
	if req.Kind == "provision" {
		if req.EnvironmentID == 0 {
			var app model.Application
			if err := s.store.DB().Preload("Environment").First(&app, req.ApplicationID).Error; err != nil {
				return nil, fmt.Errorf("应用不存在")
			}
			req.EnvironmentID = app.EnvironmentID
			req.ClusterID = app.Environment.ClusterID
		}
		var environment model.Environment
		if err := s.store.DB().First(&environment, req.EnvironmentID).Error; err != nil {
			return nil, fmt.Errorf("应用环境不存在")
		}
		if environment.ClusterID == 0 {
			return nil, fmt.Errorf("应用环境尚未关联 Kubernetes 集群")
		}
		if req.ClusterID != 0 && req.ClusterID != environment.ClusterID {
			return nil, fmt.Errorf("数据库任务集群与应用环境集群不一致")
		}
		req.ClusterID = environment.ClusterID
		if req.DatabaseInstanceID != 0 {
			req.Target = Reference(req.DatabaseInstanceID)
		} else {
			var binding model.EnvironmentDatabaseBinding
			if err := s.store.DB().Where("environment_id = ?", environment.ID).First(&binding).Error; err != nil {
				return nil, fmt.Errorf("请先为应用环境绑定 MySQL 实例")
			}
			if req.EnvironmentDatabaseInstanceID != 0 && binding.InstanceID != req.EnvironmentDatabaseInstanceID {
				return nil, fmt.Errorf("环境数据库实例已变更，请重新绑定并检查")
			}
			req.Target = Reference(binding.InstanceID)
		}
		if req.ApplicationID == 0 && len(req.Applications) == 0 {
			var apps []model.Application
			if err := s.store.DB().Where("environment_id = ?", environment.ID).Order("id").Find(&apps).Error; err != nil {
				return nil, fmt.Errorf("读取环境应用失败")
			}
			for _, app := range apps {
				var templates []model.ApplicationDeploymentTemplate
				if err := s.store.DB().Where("application_id = ? AND enabled = ?", app.ID, true).Order("id asc").Find(&templates).Error; err != nil {
					return nil, fmt.Errorf("读取应用上线模板失败")
				}
				if len(templates) > 0 {
					req.Applications = append(req.Applications, ProvisionApplicationRequest{ApplicationID: app.ID, TemplateID: templates[0].ID})
				}
			}
		}
	}
	if req.ClusterID == 0 || strings.TrimSpace(req.NodeName) == "" {
		return nil, fmt.Errorf("请选择执行集群与节点；只检查该执行位置")
	}
	if req.Image == "" {
		req.Image = DefaultImage
	}
	if strings.ContainsAny(req.Image, " \t\r\n") {
		return nil, fmt.Errorf("执行镜像无效")
	}
	if (req.Kind == "migrate" || req.Kind == "replicate" || req.Kind == "replication_discover") && req.Source == "" {
		return nil, fmt.Errorf("请选择源数据库")
	}
	if req.Kind == "replication_discover" && req.Source == req.Target {
		return nil, fmt.Errorf("源与目标不能相同")
	}
	if req.Kind == "migrate" {
		if !req.WritesStopped {
			return nil, fmt.Errorf("快照迁移前请停止所选源数据库的业务写入，并保持停写直到应用切换完成")
		}
		if len(req.Schemas) == 0 || len(req.Schemas) > 100 {
			return nil, fmt.Errorf("请选择 1–100 个业务数据库")
		}
		seen := map[string]bool{}
		for _, name := range req.Schemas {
			if !identifier.MatchString(name) || systemSchemas[strings.ToLower(name)] || seen[name] {
				return nil, fmt.Errorf("数据库名称无效、重复或属于系统库")
			}
			seen[name] = true
		}
	}
	if req.Kind == "migrate" || req.Kind == "replicate" {
		if req.Source == req.Target {
			return nil, fmt.Errorf("源与目标不能相同")
		}
		if req.StorageSize == "" {
			req.StorageSize = "10Gi"
		}
		q, err := resource.ParseQuantity(req.StorageSize)
		if err != nil || q.Sign() <= 0 {
			return nil, fmt.Errorf("快照存储容量无效")
		}
	}
	if req.Kind == "replicate" && (!identifier.MatchString(req.ReplicationUser) || req.ReplicationPassword == "") {
		return nil, fmt.Errorf("请填写源库上已创建的复制账号和密码")
	}
	if req.Kind == "replicate" && len(req.ReplicationPassword) > 32 {
		return nil, fmt.Errorf("MySQL 复制账号密码不能超过 32 字节，请使用专用复制账号")
	}
	if req.Kind == "provision" {
		if (req.ApplicationID == 0 || req.TemplateID == 0) && len(req.Applications) == 0 {
			return nil, fmt.Errorf("请选择应用和上线模板")
		}
		if req.Prefix == "" {
			req.Prefix = "DATABASE"
		}
		if !validProvisionPrefix(req.Prefix) {
			return nil, fmt.Errorf("变量前缀必须以大写字母开头，只能包含大写字母、数字和下划线")
		}
		if req.DatabaseName != "" && !identifier.MatchString(req.DatabaseName) {
			return nil, fmt.Errorf("数据库名只能由字母、数字和下划线组成，且需以字母开头")
		}
		if req.UseExistingDatabase && systemSchemas[strings.ToLower(req.DatabaseName)] {
			return nil, fmt.Errorf("不能将 MySQL 系统数据库绑定给应用")
		}
		if req.DatabaseName != "" && !req.UseExistingDatabase {
			return nil, fmt.Errorf("只有选择“数据库已存在”时才能指定数据库名")
		}
		if req.ApplicationID != 0 && req.UseExistingDatabase && req.DatabaseName == "" {
			return nil, fmt.Errorf("请填写要绑定的现有数据库名")
		}
		if req.UseExistingAccount {
			if req.ApplicationID == 0 || !req.UseExistingDatabase || req.DatabaseName == "" {
				return nil, fmt.Errorf("使用已有账号时必须指定应用和已存在的数据库")
			}
			if !identifier.MatchString(req.DatabaseUser) || len(req.DatabaseUser) > 32 || req.DatabasePassword == "" {
				return nil, fmt.Errorf("请填写有效的 MySQL 账号和密码，账号最多 32 个字符")
			}
			if len(req.DatabasePassword) > 256 {
				return nil, fmt.Errorf("数据库账号密码不能超过 256 个字符")
			}
		} else if req.DatabasePassword != "" {
			return nil, fmt.Errorf("仅选择使用已有账号时才能提交数据库账号密码")
		}
	}
	if req.Kind == "switch" && (len(req.Connections) == 0 || len(req.Connections) > 50) {
		return nil, fmt.Errorf("请选择 1–50 个已绑定的上线模板并填写目标业务连接")
	}
	if s.client == nil {
		return nil, fmt.Errorf("执行集群客户端未配置")
	}
	client, err := s.client(ctx, req.ClusterID)
	if err != nil {
		return nil, err
	}
	nodes, err := database.DeploymentNodes(ctx, client)
	if err != nil {
		return nil, err
	}
	allowed := false
	for _, n := range nodes {
		if n.Name == req.NodeName && n.DatabaseAllowed {
			allowed = true
		}
	}
	if !allowed {
		return nil, fmt.Errorf("执行节点未就绪或不允许调度数据库任务")
	}
	if req.Kind == "migrate" || req.Kind == "replicate" {
		req.StorageClass, err = database.ResolveStorageClass(ctx, client, req.StorageClass)
		if err != nil {
			return nil, err
		}
	}
	task := &model.DatabaseOperation{Kind: req.Kind, Source: req.Source, Target: req.Target, ClusterID: req.ClusterID, NodeName: req.NodeName, Status: "queued", PhaseName: Phases(req.Kind)[0]}
	err = s.store.DB().Transaction(func(tx *gorm.DB) error {
		input := jobInput{Kind: req.Kind, Schemas: req.Schemas, ReplicationUser: req.ReplicationUser, ReplicationPassword: req.ReplicationPassword}
		refs := []string{}
		if req.Source != "" && req.Kind != "detach" && req.Kind != "replication_check" {
			ep, e := s.resolve(ctx, tx, req.Source, req.ClusterID)
			if e != nil {
				return e
			}
			input.Source = ep
			refs = append(refs, req.Source)
		}
		if req.Kind == "inspect" && input.Source == nil {
			return fmt.Errorf("请选择要检查的实例")
		}
		if req.Kind != "inspect" {
			kind, id, e := ParseReference(req.Target)
			if e != nil || kind != "instance" {
				return fmt.Errorf("目标必须是已有的独立 MySQL 或外部实例")
			}
			var target model.DatabaseInstance
			if e = tx.First(&target, id).Error; e != nil {
				return e
			}
			if req.Kind == "replicate" || req.Kind == "detach" || req.Kind == "replication_check" || req.Kind == "replication_discover" {
				if target.Mode != "managed" || target.ClusterID != req.ClusterID {
					return fmt.Errorf("复制目标须为当前执行集群内的平台独立 MySQL，不能是 RDS 或 Operator 集群成员")
				}
			}
			if req.Kind == "replication_discover" {
				var relation model.DatabaseReplication
				e := tx.Where("target = ?", req.Target).First(&relation).Error
				if e != nil && !errors.Is(e, gorm.ErrRecordNotFound) {
					return e
				}
				if e == nil && relation.Source != req.Source {
					return fmt.Errorf("目标已登记其他源库的复制关系，请先核对")
				}
			}
			if req.Kind == "replicate" || req.Kind == "migrate" {
				if e = AssertNoReplication(tx, req.Target); e != nil {
					return e
				}
				var n int64
				if e = tx.Model(&model.DatabaseBinding{}).Where("instance_id = ?", id).Count(&n).Error; e != nil {
					return e
				}
				if n > 0 {
					return fmt.Errorf("目标仍被应用绑定，不能初始化或导入")
				}
			}
			if req.Kind == "detach" || req.Kind == "replication_check" {
				var relation model.DatabaseReplication
				if e = tx.Where("target = ?", req.Target).First(&relation).Error; e != nil {
					return fmt.Errorf("未找到目标的实际复制关系")
				}
				req.Source = relation.Source
				task.Source = relation.Source
				input.Channel = relation.Channel
				// Detach/check only touches the existing target, and does not require
				// the source to remain reachable or retain its administration password.
			}
			if req.Kind == "switch" {
				if e = AssertNoReplication(tx, req.Target); e != nil {
					return e
				}
				input.Connections = make([]SwitchConnection, len(req.Connections))
				seen := map[uint]bool{}
				for i, conn := range req.Connections {
					if seen[conn.BindingID] || !identifier.MatchString(conn.Database) || !identifier.MatchString(conn.Username) || conn.Password == "" {
						return fmt.Errorf("所选连接无效或重复")
					}
					seen[conn.BindingID] = true
					var binding model.DatabaseBinding
					var template model.ApplicationDeploymentTemplate
					if e = tx.First(&binding, conn.BindingID).Error; e != nil {
						return fmt.Errorf("应用绑定不存在")
					}
					if e = tx.First(&template, binding.TemplateID).Error; e != nil {
						return e
					}
					var app model.Application
					if e = tx.Preload("Environment").First(&app, binding.ApplicationID).Error; e != nil {
						return e
					}
					if target.Mode == "managed" && target.ClusterID != app.Environment.ClusterID {
						return fmt.Errorf("应用与目标 MySQL 不在同一集群")
					}
					if _, _, e = s.endpointAddress(tx, &target, app.Environment.ClusterID); e != nil {
						return e
					}
					conn.Revision = template.Revision
					input.Connections[i] = conn
					req.Connections[i].Revision = template.Revision
					req.Connections[i].Password = ""
					refs = append(refs, fmt.Sprintf("template:%d", template.ID))
				}
				// Each business credential is verified rather than using a root account.
				host, port, e := s.endpointAddress(tx, &target, req.ClusterID)
				if e != nil {
					return e
				}
				input.Target = &endpoint{Host: host, Port: port}
			} else {
				var ep *endpoint
				if req.Kind == "provision" && req.UseExistingAccount {
					host, port, addressErr := s.endpointAddress(tx, &target, req.ClusterID)
					if addressErr != nil {
						return addressErr
					}
					ep = &endpoint{Host: host, Port: port}
				} else {
					ep, e = s.resolve(ctx, tx, req.Target, req.ClusterID)
					if e != nil {
						return e
					}
				}
				input.Target = ep
				if req.Kind == "provision" {
					if target.Status != "ready" && target.Status != "registered" {
						return fmt.Errorf("数据库实例尚未就绪")
					}
					if e = AssertNoReplication(tx, req.Target); e != nil {
						return e
					}
					applications := req.Applications
					if len(applications) == 0 {
						applications = []ProvisionApplicationRequest{{ApplicationID: req.ApplicationID, TemplateID: req.TemplateID}}
					}
					if req.EnvironmentID != 0 && req.DatabaseInstanceID == 0 {
						environmentRef := fmt.Sprintf("environment-database:%d", req.EnvironmentID)
						if e = AssertUnlocked(tx, environmentRef); e != nil {
							return e
						}
						refs = append(refs, environmentRef)
					}
					input.Provisions = make([]provisionInput, 0, len(applications))
					singleTemplateRevision := uint(0)
					for _, selected := range applications {
						var app model.Application
						if e = tx.Preload("Environment").First(&app, selected.ApplicationID).Error; e != nil {
							return fmt.Errorf("应用不存在")
						}
						if app.EnvironmentID != req.EnvironmentID || app.Environment.ClusterID == 0 {
							return fmt.Errorf("应用目标环境与数据库任务环境不一致")
						}
						var template model.ApplicationDeploymentTemplate
						if e = tx.Where("id = ? AND application_id = ? AND enabled = ?", selected.TemplateID, app.ID, true).First(&template).Error; e != nil {
							return fmt.Errorf("%s：上线模板不存在或已停用", app.Name)
						}
						var existing model.DatabaseBinding
						e = tx.Where("template_id = ?", template.ID).First(&existing).Error
						if e == nil {
							refs = append(refs, Reference(existing.InstanceID))
						} else if !errors.Is(e, gorm.ErrRecordNotFound) {
							return e
						}
						if target.Mode == "managed" && target.ClusterID != app.Environment.ClusterID {
							return fmt.Errorf("应用与独立 MySQL 必须位于同一 Kubernetes 集群")
						}
						appHost, appPort, addressErr := s.endpointAddress(tx, &target, app.Environment.ClusterID)
						if addressErr != nil {
							return addressErr
						}
						databaseName, username, nameErr := databaseNamesForFlow(app.Name)
						if nameErr != nil {
							return nameErr
						}
						if req.ApplicationID != 0 && req.UseExistingDatabase && req.DatabaseName != "" {
							databaseName = req.DatabaseName
						}
						if req.ApplicationID != 0 && req.UseExistingAccount {
							username = req.DatabaseUser
						}
						if existing.ID != 0 && existing.InstanceID == target.ID && existing.DatabaseName == databaseName {
							return fmt.Errorf("%s：该模板已绑定此数据库", app.Name)
						}
						var nameBinding model.DatabaseBinding
						e = tx.Where("instance_id = ? AND (database_name = ? OR username = ?) AND template_id <> ?", target.ID, databaseName, username, template.ID).First(&nameBinding).Error
						if e == nil {
							return fmt.Errorf("%s：数据库实例已登记相同库名或账号，请检查环境隔离", app.Name)
						}
						if !errors.Is(e, gorm.ErrRecordNotFound) {
							return e
						}
						password := ""
						if req.ApplicationID != 0 && req.UseExistingAccount {
							password = req.DatabasePassword
						} else if existing.ID != 0 && existing.InstanceID == target.ID && existing.Username == username {
							secrets := map[string]string{}
							if template.EncryptedSecrets != "" {
								plain, decryptErr := security.Decrypt(s.key, template.EncryptedSecrets)
								if decryptErr != nil || json.Unmarshal([]byte(plain), &secrets) != nil {
									return fmt.Errorf("%s：无法安全读取当前应用账号凭据", app.Name)
								}
							}
							password = secrets[existing.Prefix+"_PASSWORD"]
							if password == "" {
								return fmt.Errorf("%s：当前模板缺少已绑定账号的密码，不能安全复用该账号", app.Name)
							}
						} else {
							var passwordErr error
							password, passwordErr = newApplicationDatabasePassword()
							if passwordErr != nil {
								return fmt.Errorf("生成应用数据库密码失败")
							}
						}
						input.Provisions = append(input.Provisions, provisionInput{ApplicationID: app.ID, TemplateID: template.ID, Prefix: req.Prefix, DatabaseName: databaseName, Username: username, Password: password, UseExistingDatabase: req.UseExistingDatabase || req.ApplicationID == 0, RequireExistingDatabase: req.ApplicationID != 0 && req.UseExistingDatabase, UseExistingAccount: req.ApplicationID != 0 && req.UseExistingAccount, AppHost: appHost, AppPort: appPort})
						if len(applications) == 1 {
							singleTemplateRevision = template.Revision
						}
						refs = append(refs, fmt.Sprintf("template:%d", template.ID))
					}
					if len(input.Provisions) == 0 {
						return fmt.Errorf("环境内应用数据库已接入，无需重复初始化")
					}
					if len(input.Provisions) == 1 {
						input.Provision = &input.Provisions[0]
						req.ApplicationID, req.TemplateID = input.Provision.ApplicationID, input.Provision.TemplateID
						req.DatabaseName, req.DatabaseUser, req.TemplateRevision = input.Provision.DatabaseName, input.Provision.Username, singleTemplateRevision
					}
				}
			}
			refs = append(refs, req.Target)
		}
		req.ReplicationPassword = ""
		req.ReplicationUser = ""
		req.DatabasePassword = ""
		for i := range req.Connections {
			req.Connections[i].Password = ""
		}
		raw, e := json.Marshal(req)
		if e != nil {
			return e
		}
		task.Spec = string(raw)
		if e = tx.Create(task).Error; e != nil {
			return e
		}
		if req.Kind == "replicate" {
			input.Channel = fmt.Sprintf("cylism_%d", task.ID)
		}
		raw, e = json.Marshal(input)
		if e != nil {
			return e
		}
		task.EncryptedInput, e = security.Encrypt(s.key, string(raw))
		if e != nil {
			return e
		}
		if e = tx.Save(task).Error; e != nil {
			return e
		}
		seen := map[string]bool{}
		for _, ref := range refs {
			if seen[ref] {
				continue
			}
			seen[ref] = true
			if e = tx.Create(&model.DatabaseOperationLock{Resource: ref, TaskID: task.ID}).Error; e != nil {
				return fmt.Errorf("资源已有任务占用，请等待完成或终止原任务")
			}
		}
		return tx.Create(&model.DatabaseOperationLog{TaskID: task.ID, Message: "已创建独立数据库任务；暂停将在当前阶段结束后生效"}).Error
	})
	return task, err
}

func (s *Service) QueueDeployment(tx *gorm.DB, item *model.DatabaseInstance) error {
	req := Request{Kind: "deploy", Target: Reference(item.ID), ClusterID: item.ClusterID, NodeName: item.NodeName}
	raw, _ := json.Marshal(req)
	task := model.DatabaseOperation{Kind: "deploy", Target: req.Target, ClusterID: req.ClusterID, NodeName: req.NodeName, Spec: string(raw), Status: "queued", PhaseName: Phases("deploy")[0]}
	if err := tx.Create(&task).Error; err != nil {
		return err
	}
	if err := tx.Create(&model.DatabaseOperationLock{Resource: req.Target, TaskID: task.ID}).Error; err != nil {
		return err
	}
	return tx.Create(&model.DatabaseOperationLog{TaskID: task.ID, Message: "已创建独立 MySQL 部署任务"}).Error
}

func (s *Service) endpointAddress(tx *gorm.DB, item *model.DatabaseInstance, clusterID uint) (string, int, error) {
	if item.Mode == "managed" && item.ClusterID != clusterID {
		return "", 0, fmt.Errorf("独立 MySQL 当前仅支持同一 Kubernetes 集群内访问")
	}
	var gw model.DatabaseGateway
	err := tx.Where("instance_id = ?", item.ID).First(&gw).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if item.ConnectionMode == "gateway" {
			return "", 0, fmt.Errorf("请先配置私网网关")
		}
		return item.Host, item.Port, nil
	}
	if err != nil {
		return "", 0, err
	}
	// Historical node diagnostics also used "error". Like the interactive
	// terminal, try the configured Service from the explicitly selected node;
	// its real TLS/database connection decides whether the task can proceed.
	// Do not change gateway status, routing or access controls here.
	if gw.ClusterID != clusterID || (gw.Status != "ready" && gw.Status != "degraded" && gw.Status != "error") {
		return "", 0, fmt.Errorf("私网网关未部署到当前执行集群或已停用")
	}
	var count int64
	if err = tx.Model(&model.DatabaseGatewayTask{}).Where("gateway_id = ? AND status IN ?", gw.ID, []string{"queued", "running"}).Count(&count).Error; err != nil {
		return "", 0, err
	}
	if count > 0 {
		return "", 0, fmt.Errorf("私网网关仍有变更任务")
	}
	return gateway.ServiceHost(gw.ID), 3306, nil
}

func (s *Service) resolve(ctx context.Context, tx *gorm.DB, ref string, clusterID uint) (*endpoint, error) {
	kind, id, err := ParseReference(ref)
	if err != nil {
		return nil, err
	}
	var encrypted string
	ep := &endpoint{}
	if kind == "cluster" {
		var cluster model.MySQLCluster
		if err = tx.First(&cluster, id).Error; err != nil {
			return nil, err
		}
		if cluster.ClusterID != clusterID || cluster.Status != "ready" {
			return nil, fmt.Errorf("源 Operator 集群须在执行集群内并处于运行状态")
		}
		client, e := s.client(ctx, clusterID)
		if e != nil {
			return nil, e
		}
		secret, e := client.Clientset.CoreV1().Secrets(cluster.Namespace).Get(ctx, cluster.ResourceName+"-root", metav1.GetOptions{})
		if e != nil {
			return nil, fmt.Errorf("读取源集群管理凭据失败")
		}
		ep.User = string(secret.Data["rootUser"])
		if ep.User == "" {
			ep.User = "root"
		}
		ep.Password = string(secret.Data["rootPassword"])
		ep.Host = cluster.ResourceName + "." + cluster.Namespace + ".svc.cluster.local"
		ep.Port = 3306
		if ep.Password == "" {
			return nil, fmt.Errorf("源集群缺少管理凭据")
		}
		return ep, nil
	}
	var item model.DatabaseInstance
	if err = tx.First(&item, id).Error; err != nil {
		return nil, err
	}
	ep.Host, ep.Port, err = s.endpointAddress(tx, &item, clusterID)
	if err != nil {
		return nil, err
	}
	if item.Mode == "managed" {
		ep.User = "root"
		encrypted = item.EncryptedRoot
	} else {
		ep.User = item.AdminUsername
		encrypted = item.EncryptedAdmin
	}
	if ep.User == "" || encrypted == "" {
		return nil, fmt.Errorf("请先配置实例管理账号（与业务账号分开）")
	}
	ep.Password, err = security.Decrypt(s.key, encrypted)
	if err != nil {
		return nil, fmt.Errorf("读取实例管理凭据失败")
	}
	return ep, nil
}

func (s *Service) Control(id uint, action string) error {
	return s.store.DB().Transaction(func(tx *gorm.DB) error {
		var task model.DatabaseOperation
		if err := tx.First(&task, id).Error; err != nil {
			return err
		}
		switch action {
		case "pause":
			if task.Status != "queued" && task.Status != "running" {
				return fmt.Errorf("当前任务不能暂停")
			}
			task.PauseRequested = true
		case "resume":
			if task.Status == "failed" && task.Kind == "provision" {
				if strings.Contains(task.LastError, "目标已存在该数据库") || strings.Contains(task.LastError, "数据库与账号状态不一致") || strings.Contains(task.LastError, "验证已有应用账号失败") || strings.Contains(task.LastError, "错误码 1045") {
					return fmt.Errorf("该失败发生在资源创建前或归属校验时。请检查 MySQL 资源，确认归属后重新发起任务")
				}
				plain, err := security.Decrypt(s.key, task.EncryptedInput)
				if err != nil {
					return fmt.Errorf("读取数据库任务凭据失败")
				}
				var input jobInput
				if err = json.Unmarshal([]byte(plain), &input); err != nil || (input.Provision == nil && len(input.Provisions) == 0) {
					return fmt.Errorf("数据库任务缺少可恢复的凭据")
				}
				if input.Provision != nil {
					input.Provision.ResumePartial = true
				}
				for i := range input.Provisions {
					input.Provisions[i].ResumePartial = true
				}
				restored, err := json.Marshal(input)
				if err != nil {
					return err
				}
				task.EncryptedInput, err = security.Encrypt(s.key, string(restored))
				if err != nil {
					return fmt.Errorf("保存安全重试参数失败")
				}
				task.LastError = ""
				task.Status = "queued"
			} else if task.Status == "paused" {
				task.PauseRequested = false
				task.Status = "queued"
			} else {
				return fmt.Errorf("仅暂停的任务可继续；失败任务请查看日志后终止并处理目标")
			}
		case "cancel":
			if task.Status == "succeeded" || task.Status == "cancelled" {
				return fmt.Errorf("任务已结束")
			}
			if task.Kind == "provision" && task.Status == "running" {
				return fmt.Errorf("数据库创建已开始，请等待账号与模板配置完成")
			}
			task.Status = "cancelling"
			task.PauseRequested = false
		default:
			return fmt.Errorf("操作无效")
		}
		if err := tx.Save(&task).Error; err != nil {
			return err
		}
		return tx.Create(&model.DatabaseOperationLog{TaskID: id, Message: map[string]string{"pause": "已请求暂停：当前阶段完成后暂停，不中断导入", "resume": "已继续任务", "cancel": "已请求终止；等待执行 Pod 退出后释放资源锁，保留目标数据和快照"}[action]}).Error
	})
}

func (s *Service) Reconcile(ctx context.Context) {
	if !s.mu.TryLock() {
		return
	}
	defer s.mu.Unlock()
	var tasks []model.DatabaseOperation
	if s.store.DB().Where("status IN ? OR cleanup_pending = ?", []string{"queued", "running", "cancelling"}, true).Order("id").Find(&tasks).Error != nil {
		return
	}
	for i := range tasks {
		if ctx.Err() != nil {
			return
		}
		s.reconcile(ctx, &tasks[i])
	}
}

func (s *Service) reconcile(ctx context.Context, task *model.DatabaseOperation) {
	if task.Status == "succeeded" || task.Status == "cancelled" {
		if err := s.cleanup(ctx, task); err == nil {
			_ = s.store.DB().Model(task).Update("cleanup_pending", false).Error
		}
		return
	}
	if task.Status == "cancelling" {
		if !task.CancellationSettled && ((task.Kind == "replicate" && task.Phase >= 3) || task.Kind == "detach") {
			done, err := s.settle(ctx, task)
			if err != nil || !done {
				s.progress(task, "终止中：等待执行 Pod 退出并核对实际复制通道；不可达时保留资源锁")
				return
			}
			if err := s.store.DB().Model(task).Update("cancellation_settled", true).Error; err != nil {
				return
			}
		}
		if err := s.cleanup(ctx, task); err != nil {
			s.progress(task, "等待执行 Pod 退出；若集群不可达将保留资源锁")
			return
		}
		message := "已终止；目标数据和迁移快照保留，复用目标前请检查部分导入或复制状态"
		if task.Kind == "deploy" {
			message = "已终止部署任务；已经创建的实例和数据卷保留，可刷新部署状态或重新部署"
		}
		if task.Kind == "resize" {
			message = "已终止等待资源调整；已提交的资源和参数保留，不会回滚或停止实例。请查看运行状态后继续处理"
		}
		if task.Kind == "switch" && task.ConnectionsApplied {
			message = "已终止任务；所选连接模板已经保存，请到应用页面核对并决定是否发布"
		}
		s.finish(task, "cancelled", message)
		return
	}
	var req Request
	if json.Unmarshal([]byte(task.Spec), &req) != nil {
		s.fail(task, "任务配置损坏")
		return
	}
	// Pause an unsubmitted phase immediately. A submitted Job is allowed to
	// reach its checkpoint; never kill an import just to implement a pause.
	if task.PauseRequested && task.Status == "queued" {
		s.pause(task)
		return
	}
	// Mark running before submission. Missing Jobs can only be submitted by the
	// deterministic phase executor; created Jobs are never automatically deleted.
	if task.Status == "queued" {
		update := s.store.DB().Model(task).Where("status = ? AND pause_requested = ?", "queued", false).Update("status", "running")
		if update.Error != nil || update.RowsAffected != 1 {
			return
		}
		task.Status = "running"
	}
	done, result, err := s.execute(ctx, task, req)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.fail(task, err.Error())
		return
	}
	if !done {
		if result != "" {
			s.progress(task, result)
		}
		return
	}
	// Update stage and relation atomically. Action requests arriving while a
	// phase runs are reloaded rather than overwritten by a stale task snapshot.
	err = s.store.DB().Transaction(func(tx *gorm.DB) error {
		var latest model.DatabaseOperation
		if e := tx.First(&latest, task.ID).Error; e != nil {
			return e
		}
		if latest.Status != "running" {
			return nil
		}
		if e := tx.Create(&model.DatabaseOperationLog{TaskID: task.ID, Message: latest.PhaseName + "：完成"}).Error; e != nil {
			return e
		}
		if latest.Kind == "provision" && latest.Phase == 1 {
			plain, decryptErr := security.Decrypt(s.key, latest.EncryptedInput)
			if decryptErr != nil {
				return fmt.Errorf("读取数据库配置任务失败")
			}
			var input jobInput
			if unmarshalErr := json.Unmarshal([]byte(plain), &input); unmarshalErr != nil {
				return fmt.Errorf("读取数据库配置任务失败")
			}
			if finalizeErr := s.finalizeProvision(tx, &latest, input); finalizeErr != nil {
				return finalizeErr
			}
		}
		if latest.Kind == "replicate" && latest.Phase == 3 {
			var relation model.DatabaseReplication
			err := tx.Where("target = ?", latest.Target).First(&relation).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				relation = model.DatabaseReplication{Source: latest.Source, Target: latest.Target, TaskID: latest.ID, Channel: fmt.Sprintf("cylism_%d", latest.ID), Status: "checking"}
				if e := tx.Create(&relation).Error; e != nil {
					return e
				}
			} else if err != nil {
				return err
			}
		}
		latest.Phase++
		latest.Progress = ""
		latest.Result = result
		if latest.Phase >= len(Phases(latest.Kind)) {
			if latest.Kind == "inspect" {
				if e := saveInspectionMetadata(tx, &latest); e != nil {
					return e
				}
			}
			if latest.Kind == "replication_discover" || latest.Kind == "replication_check" || (latest.Kind == "replicate" && result != "") {
				if e := recordReplicationObservation(tx, &latest, result); e != nil {
					return e
				}
			}
			if latest.Kind == "replicate" {
				if e := tx.Model(&model.DatabaseReplication{}).Where("target = ? AND task_id = ?", latest.Target, latest.ID).Update("status", "running").Error; e != nil {
					return e
				}
			}
			if latest.Kind == "detach" {
				if e := tx.Where("target = ?", latest.Target).Delete(&model.DatabaseReplication{}).Error; e != nil {
					return e
				}
			}
			latest.Status = "succeeded"
			latest.PhaseName = "已完成"
			latest.EncryptedInput = ""
			latest.CleanupPending = true
			if e := tx.Where("task_id = ?", latest.ID).Delete(&model.DatabaseOperationLock{}).Error; e != nil {
				return e
			}
		} else {
			latest.PhaseName = Phases(latest.Kind)[latest.Phase]
			latest.Status = "queued"
			if latest.PauseRequested {
				latest.Status = "paused"
			}
		}
		return tx.Save(&latest).Error
	})
	if err != nil {
		if task.Kind == "provision" {
			s.progress(task, "数据库已创建，模板配置保存重试中；请保留此任务")
			return
		}
		s.fail(task, "记录阶段结果失败；请保留任务并检查数据库状态")
	}
	// Terminal tasks remain in reconciliation until all credential-bearing
	// execution resources are removed. Snapshot PVCs are deliberately retained.
}
func (s *Service) pause(task *model.DatabaseOperation) {
	_ = s.store.DB().Model(task).Where("status = ? AND pause_requested = ?", "queued", true).Updates(map[string]any{"status": "paused", "progress": "已在阶段检查点暂停"}).Error
}
func (s *Service) progress(task *model.DatabaseOperation, value string) {
	if task.Progress == value {
		return
	}
	_ = s.store.DB().Model(task).Update("progress", value).Error
}
func (s *Service) fail(task *model.DatabaseOperation, message string) {
	_ = s.store.DB().Transaction(func(tx *gorm.DB) error {
		update := tx.Model(task).Where("status IN ?", []string{"queued", "running"}).Updates(map[string]any{"status": "failed", "last_error": message})
		if update.Error != nil || update.RowsAffected != 1 {
			return update.Error
		}
		if task.Kind == "replication_check" || task.Kind == "replicate" {
			_ = tx.Model(&model.DatabaseReplication{}).Where("target = ?", task.Target).Update("status", "error").Error
		}
		if task.Kind == "deploy" {
			_, id, _ := ParseReference(task.Target)
			if err := tx.Model(&model.DatabaseInstance{}).Where("id = ?", id).Updates(map[string]any{"status": "error", "last_error": message}).Error; err != nil {
				return err
			}
		}
		return tx.Create(&model.DatabaseOperationLog{TaskID: task.ID, Message: message + "；保留资源锁，请检查后终止此任务"}).Error
	})
}
func (s *Service) finish(task *model.DatabaseOperation, status, message string) {
	_ = s.store.DB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(task).Updates(map[string]any{"status": status, "progress": message, "encrypted_input": "", "cleanup_pending": true}).Error; err != nil {
			return err
		}
		if err := tx.Where("task_id = ?", task.ID).Delete(&model.DatabaseOperationLock{}).Error; err != nil {
			return err
		}
		return tx.Create(&model.DatabaseOperationLog{TaskID: task.ID, Message: message}).Error
	})
}
