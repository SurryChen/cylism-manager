package cloud

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/service/audit"
	"gorm.io/gorm"
)

var (
	ossBucketName           = regexp.MustCompile("^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$")
	ossAccountID            = regexp.MustCompile("^[0-9]{1,32}$")
	ossPrefixPart           = regexp.MustCompile("^[A-Za-z0-9._-]+$")
	ossRegion               = regexp.MustCompile("^[a-z]{2}-[a-z0-9]+(-[a-z0-9]+)*$")
	ErrOSSCredentialStorage = errors.New("保存或读取凭据记录失败，请刷新后重试")
	ErrOSSScopeExists       = errors.New("该云账号、存储桶和前缀已有凭据记录，请使用现有记录")
)

type OSSCredentialProvider interface {
	InspectCredentialBucket(context.Context, string, string) (OSSCredentialBucket, error)
	CredentialAccount(context.Context) (string, error)
	EnsureCredentialUser(context.Context, string, string, string) (string, error)
	EnsureCredentialPolicy(context.Context, string, string, string) error
	EnsureCredentialAttachment(context.Context, string) error
	ListCredentialKeys(context.Context, string) ([]model.OSSCredentialKey, error)
	CreateCredentialKey(context.Context, string) (OSSIssuedKey, error)
	DisableCredentialKey(context.Context, string, string) error
	DeleteCredentialKey(context.Context, string, string) error
}

type OSSCredentialBucket struct{ Account, Region, ACL, Versioning string }
type OSSIssuedKey struct {
	ID     string `json:"access_key_id"`
	Secret string `json:"access_key_secret"`
}
type OSSCredentialScope struct {
	Account     string   `json:"account_id"`
	Bucket      string   `json:"bucket"`
	Region      string   `json:"region"`
	Application string   `json:"application"`
	Prefix      string   `json:"prefix"`
	Versioned   bool     `json:"versioned"`
	Actions     []string `json:"actions"`
	Resource    string   `json:"resource"`
}
type OSSCredentialInput struct {
	Application string `json:"application"`
	Prefix      string `json:"prefix"`
	Account     string `json:"account_id"`
	Versioned   *bool  `json:"versioned"`
}

type OSSCredentialRepository interface {
	ListOSSCredentials(uint, string) ([]model.OSSApplicationCredential, error)
	ReserveOSSCredential(*model.OSSApplicationCredential, *model.AuditLog) (bool, error)
	LeaseOSSCredential(uint, string, uint, string, time.Time, time.Time) (*model.OSSApplicationCredential, error)
	SaveOSSCredential(*model.OSSApplicationCredential, string, *model.AuditLog) error
	ReleaseOSSCredential(uint, string) error
}

type OSSCredentialService struct {
	cloud *Service
	repo  OSSCredentialRepository
}

func NewOSSCredentialService(cloud *Service, repo OSSCredentialRepository) *OSSCredentialService {
	return &OSSCredentialService{cloud: cloud, repo: repo}
}

func (s *OSSCredentialService) provider(connection uint) (OSSCredentialProvider, error) {
	item, provider, err := s.cloud.provider(connection)
	if err != nil {
		return nil, err
	}
	ram, ok := provider.(OSSCredentialProvider)
	if !ok || item.Provider != "aliyun" {
		return nil, errors.New("应用访问凭据仅支持阿里云 OSS")
	}
	return ram, nil
}

func (s *OSSCredentialService) List(connection uint, bucket string) ([]model.OSSApplicationCredential, error) {
	if !ossBucketName.MatchString(bucket) {
		return nil, errors.New("存储桶名称无效")
	}
	items, err := s.repo.ListOSSCredentials(connection, bucket)
	if err != nil {
		return nil, ErrOSSCredentialStorage
	}
	return items, nil
}

func (s *OSSCredentialService) Preview(ctx context.Context, connection uint, bucket, region string, input OSSCredentialInput) (OSSCredentialScope, error) {
	if !ossBucketName.MatchString(bucket) || !ossRegion.MatchString(region) {
		return OSSCredentialScope{}, errors.New("存储桶名称或地域无效")
	}
	name := strings.TrimSpace(input.Application)
	prefix := strings.TrimSuffix(strings.TrimSpace(input.Prefix), "/")
	if name == "" || utf8.RuneCountInString(name) > 128 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return OSSCredentialScope{}, errors.New("请输入 1–128 个字符的应用名称")
	}
	if len(prefix) >= 512 {
		return OSSCredentialScope{}, errors.New("对象前缀过长")
	}
	for _, segment := range strings.Split(prefix, "/") {
		if !ossPrefixPart.MatchString(segment) || segment == "." || segment == ".." {
			return OSSCredentialScope{}, errors.New("前缀各段只允许字母、数字、点、下划线和连字符，且不能为 . 或 ..")
		}
	}
	provider, err := s.provider(connection)
	if err != nil {
		return OSSCredentialScope{}, err
	}
	info, err := provider.InspectCredentialBucket(ctx, bucket, region)
	if err != nil {
		return OSSCredentialScope{}, err
	}
	if !ossAccountID.MatchString(info.Account) || info.Region != region || info.ACL != "private" {
		return OSSCredentialScope{}, errors.New("仅可对当前云账号和地域下的私有 Bucket 签发凭据")
	}
	switch info.Versioning {
	case "", "Enabled", "Suspended":
	default:
		return OSSCredentialScope{}, errors.New("无法确认 Bucket 版本控制状态")
	}
	result := OSSCredentialScope{Account: info.Account, Bucket: bucket, Region: region, Application: name, Prefix: prefix + "/", Versioned: info.Versioning != ""}
	result.Actions, result.Resource = credentialGrant(result.Account, result.Bucket, result.Prefix, result.Versioned)
	return result, nil
}

func credentialGrant(account, bucket, prefix string, versioned bool) ([]string, string) {
	actions := []string{"oss:GetObject", "oss:PutObject", "oss:DeleteObject"}
	if versioned {
		actions = append(actions, "oss:DeleteObjectVersion")
	}
	return actions, "acs:oss:*:" + account + ":" + bucket + "/" + prefix + "*"
}

func credentialPolicy(item *model.OSSApplicationCredential) string {
	actions, resource := credentialGrant(item.AccountID, item.Bucket, item.Prefix, item.Versioned)
	document := map[string]any{"Version": "1", "Statement": []any{map[string]any{"Effect": "Allow", "Action": actions, "Resource": []string{resource}}}}
	encoded, _ := json.Marshal(document)
	return string(encoded)
}

func (s *OSSCredentialService) Create(ctx context.Context, connection uint, bucket, region string, input OSSCredentialInput, actor audit.Actor, requestID string) (OSSIssuedKey, error) {
	scope, err := s.Preview(ctx, connection, bucket, region, input)
	if err != nil {
		return OSSIssuedKey{}, err
	}
	if input.Account != scope.Account || input.Versioned == nil || *input.Versioned != scope.Versioned {
		return OSSIssuedKey{}, errors.New("授权范围已变化，请重新预览并确认")
	}
	item := &model.OSSApplicationCredential{ConnectionID: connection, AccountID: scope.Account, Bucket: scope.Bucket, Prefix: scope.Prefix, Region: scope.Region, Application: scope.Application, Versioned: scope.Versioned, RAMName: "cylism-oss-" + randomCredentialID()}
	event := credentialAudit(item, actor, requestID, "issue", model.AuditOutcomeAccepted, "登记应用凭据签发", "")
	created, err := s.repo.ReserveOSSCredential(item, event)
	if err != nil {
		return OSSIssuedKey{}, ErrOSSCredentialStorage
	}
	if !created {
		return OSSIssuedKey{}, ErrOSSScopeExists
	}
	return s.Issue(ctx, connection, bucket, item.ID, actor, requestID)
}

type credentialOperation struct {
	repo      OSSCredentialRepository
	item      *model.OSSApplicationCredential
	lease     string
	actor     audit.Actor
	requestID string
	action    string
}

func (s *OSSCredentialService) lease(connection uint, bucket string, id uint, actor audit.Actor, requestID, action string) (*credentialOperation, error) {
	lease := randomCredentialID()
	now := time.Now().UTC()
	item, err := s.repo.LeaseOSSCredential(connection, bucket, id, lease, now, now.Add(3*time.Minute))
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, model.ErrOSSCredentialBusy) {
		return nil, err
	}
	if err != nil {
		return nil, ErrOSSCredentialStorage
	}
	return &credentialOperation{s.repo, item, lease, actor, requestID, action}, nil
}

func (o *credentialOperation) save(event *model.AuditLog) error {
	if err := o.repo.SaveOSSCredential(o.item, o.lease, event); err != nil {
		return ErrOSSCredentialStorage
	}
	return nil
}
func (o *credentialOperation) record(outcome, summary, key string) error {
	return o.save(credentialAudit(o.item, o.actor, o.requestID, o.action, outcome, summary, key))
}
func (o *credentialOperation) fail(err error) error {
	o.item.LastError = err.Error()
	if recordErr := o.record(model.AuditOutcomeFailed, "应用凭据操作失败", ""); recordErr != nil {
		return recordErr
	}
	return err
}
func (o *credentialOperation) finish() { _ = o.repo.ReleaseOSSCredential(o.item.ID, o.lease) }

func (s *OSSCredentialService) Issue(ctx context.Context, connection uint, bucket string, id uint, actor audit.Actor, requestID string) (OSSIssuedKey, error) {
	operation, err := s.lease(connection, bucket, id, actor, requestID, "issue")
	if err != nil {
		return OSSIssuedKey{}, err
	}
	defer operation.finish()
	item := operation.item
	if len(item.Keys) != 0 {
		operation.action = "rotate"
	}
	item.LastError = ""
	if err := operation.record(model.AuditOutcomeAccepted, "开始签发应用访问密钥", ""); err != nil {
		return OSSIssuedKey{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	key, err := s.issue(ctx, operation)
	if err != nil {
		return OSSIssuedKey{}, operation.fail(err)
	}
	return key, nil
}

func (s *OSSCredentialService) issue(ctx context.Context, o *credentialOperation) (OSSIssuedKey, error) {
	item := o.item
	provider, err := s.provider(item.ConnectionID)
	if err != nil {
		return OSSIssuedKey{}, err
	}
	info, err := provider.InspectCredentialBucket(ctx, item.Bucket, item.Region)
	if err != nil {
		return OSSIssuedKey{}, err
	}
	versioned := info.Versioning == "Enabled" || info.Versioning == "Suspended"
	if info.Account != item.AccountID || info.Region != item.Region || info.ACL != "private" || versioned != item.Versioned || info.Versioning != "" && !versioned {
		return OSSIssuedKey{}, errors.New("Bucket 归属、私有状态或版本控制已变化，请核对后重试")
	}
	if err := ensureCredentialGrant(ctx, o, provider); err != nil {
		return OSSIssuedKey{}, err
	}
	if err := reconcileCredentialKeys(ctx, o, provider); err != nil {
		return OSSIssuedKey{}, err
	}
	now := time.Now().UTC()
	item.PendingIssue = &now
	if err := o.save(nil); err != nil {
		return OSSIssuedKey{}, err
	}
	if err := ctx.Err(); err != nil {
		item.PendingIssue = nil
		return OSSIssuedKey{}, errors.New("请求已取消，请重试签发")
	}
	key, err := provider.CreateCredentialKey(ctx, item.RAMName)
	item.UnresolvedKeyID = key.ID
	if err != nil {
		return OSSIssuedKey{}, err
	}
	if key.ID == "" || key.Secret == "" {
		return OSSIssuedKey{}, errors.New("阿里云未返回完整的 AccessKey，请先核对云端密钥")
	}
	if err := o.save(nil); err != nil {
		return OSSIssuedKey{}, err
	}
	item.Keys = append(item.Keys, model.OSSCredentialKey{ID: key.ID, Status: "active", CreatedAt: now})
	item.PendingIssue, item.UnresolvedKeyID = nil, ""
	if err := o.record(model.AuditOutcomeSucceeded, "已签发应用访问密钥", key.ID); err != nil {
		item.Keys = item.Keys[:len(item.Keys)-1]
		item.PendingIssue, item.UnresolvedKeyID = &now, key.ID
		return OSSIssuedKey{}, err
	}
	return key, nil
}

func ensureCredentialGrant(ctx context.Context, o *credentialOperation, provider OSSCredentialProvider) error {
	item := o.item
	marker := "Managed by Cylism Manager: " + item.RAMName
	id, err := provider.EnsureCredentialUser(ctx, item.RAMName, marker, item.RAMUserID)
	if err != nil {
		return err
	}
	if id == "" || item.RAMUserID != "" && item.RAMUserID != id {
		return errors.New("RAM 用户身份已变化，请在阿里云控制台核实")
	}
	item.RAMUserID, item.Steps.User = id, true
	if err := o.save(nil); err != nil {
		return err
	}
	if err := provider.EnsureCredentialPolicy(ctx, item.RAMName, marker, credentialPolicy(item)); err != nil {
		return err
	}
	item.Steps.Policy = true
	if err := o.save(nil); err != nil {
		return err
	}
	if err := provider.EnsureCredentialAttachment(ctx, item.RAMName); err != nil {
		return err
	}
	item.Steps.Attached = true
	return o.save(nil)
}

func reconcileCredentialKeys(ctx context.Context, o *credentialOperation, provider OSSCredentialProvider) error {
	item := o.item
	keys, err := provider.ListCredentialKeys(ctx, item.RAMName)
	if err != nil {
		return err
	}
	cloudKeys := make(map[string]string, len(keys))
	for _, key := range keys {
		cloudKeys[key.ID] = key.Status
	}
	if id := item.UnresolvedKeyID; id != "" {
		status, exists := cloudKeys[id]
		if !exists && item.PendingIssue != nil && time.Since(*item.PendingIssue) < time.Minute {
			return errors.New("上次签发的密钥尚未出现在 RAM 列表中，请满一分钟后重试")
		}
		if exists && status != "inactive" {
			if err := provider.DisableCredentialKey(ctx, item.RAMName, id); err != nil {
				return err
			}
			cloudKeys[id] = "inactive"
		}
		if exists {
			createdAt := time.Now().UTC()
			if item.PendingIssue != nil {
				createdAt = *item.PendingIssue
			}
			item.Keys = append(item.Keys, model.OSSCredentialKey{ID: id, Status: "inactive", CreatedAt: createdAt})
		}
		item.PendingIssue, item.UnresolvedKeyID = nil, ""
		if err := o.record(model.AuditOutcomeSucceeded, "核对并清理未交付的密钥状态", id); err != nil {
			return err
		}
	}
	for i := range item.Keys {
		status, exists := cloudKeys[item.Keys[i].ID]
		if !exists {
			status = "deleted"
		}
		item.Keys[i].Status = status
		delete(cloudKeys, item.Keys[i].ID)
	}
	if err := o.save(nil); err != nil {
		return err
	}
	if len(cloudKeys) > 0 {
		for id := range cloudKeys {
			return fmt.Errorf("RAM 中发现未登记的密钥 %s，请先在阿里云控制台核实并处理，再重试", id)
		}
	}
	if item.PendingIssue != nil && time.Since(*item.PendingIssue) < time.Minute {
		return errors.New("上次签发结果尚未确定，请满一分钟后重试以核对 RAM 密钥")
	}
	if len(keys) >= 2 {
		return errors.New("RAM 用户的两把 AccessKey 名额已用完。切换并验证后停用旧密钥，再在 Manager 删除已停用的密钥")
	}
	return nil
}

func (s *OSSCredentialService) Disable(ctx context.Context, connection uint, bucket string, id uint, keyID string, actor audit.Actor, requestID string) error {
	return s.changeKey(ctx, connection, bucket, id, keyID, actor, requestID, false)
}

func (s *OSSCredentialService) DeleteKey(ctx context.Context, connection uint, bucket string, id uint, keyID string, actor audit.Actor, requestID string) error {
	return s.changeKey(ctx, connection, bucket, id, keyID, actor, requestID, true)
}

func (s *OSSCredentialService) changeKey(ctx context.Context, connection uint, bucket string, id uint, keyID string, actor audit.Actor, requestID string, remove bool) error {
	action, label := "disable", "停用"
	if remove {
		action, label = "delete", "删除"
	}
	o, err := s.lease(connection, bucket, id, actor, requestID, action)
	if err != nil {
		return err
	}
	defer o.finish()
	for i := range o.item.Keys {
		key := &o.item.Keys[i]
		if key.ID != keyID {
			continue
		}
		if err := o.record(model.AuditOutcomeAccepted, "开始"+label+"应用访问密钥", keyID); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if err := s.updateCloudKey(ctx, o.item, key, remove); err != nil {
			return o.fail(err)
		}
		o.item.LastError = ""
		return o.record(model.AuditOutcomeSucceeded, "已核对应用访问密钥"+label+"状态", keyID)
	}
	return errors.New("此密钥不属于该应用凭据")
}

func (s *OSSCredentialService) updateCloudKey(ctx context.Context, item *model.OSSApplicationCredential, key *model.OSSCredentialKey, remove bool) error {
	provider, err := s.provider(item.ConnectionID)
	if err != nil {
		return err
	}
	account, err := provider.CredentialAccount(ctx)
	if err != nil {
		return err
	}
	if account != item.AccountID {
		return errors.New("云连接的阿里云账号已变化")
	}
	if item.RAMUserID == "" {
		return errors.New("无法核对已登记的 RAM 用户身份")
	}
	id, err := provider.EnsureCredentialUser(ctx, item.RAMName, "Managed by Cylism Manager: "+item.RAMName, item.RAMUserID)
	if err != nil {
		return err
	}
	if id != item.RAMUserID {
		return errors.New("RAM 用户身份已变化，请在阿里云控制台核实")
	}
	keys, err := provider.ListCredentialKeys(ctx, item.RAMName)
	if err != nil {
		return err
	}
	for _, current := range keys {
		if current.ID != key.ID {
			continue
		}
		if remove {
			if current.Status != "inactive" {
				key.Status = current.Status
				return errors.New("只能删除已停用的密钥，请先完成切换和停用")
			}
			if err := provider.DeleteCredentialKey(ctx, item.RAMName, key.ID); err != nil {
				return err
			}
			break
		}
		if current.Status != "inactive" {
			if err := provider.DisableCredentialKey(ctx, item.RAMName, key.ID); err != nil {
				return err
			}
		}
		key.Status = "inactive"
		return nil
	}
	key.Status = "deleted"
	return nil
}

func (s *OSSCredentialService) SetRotationReminder(connection uint, bucket string, id uint, days int, actor audit.Actor, requestID string) error {
	if days < 0 || days > 3650 {
		return errors.New("轮换提醒周期须为 0–3650 天，0 表示关闭")
	}
	o, err := s.lease(connection, bucket, id, actor, requestID, "rotation_reminder")
	if err != nil {
		return err
	}
	defer o.finish()
	o.item.RotationDays = days
	return o.record(model.AuditOutcomeSucceeded, fmt.Sprintf("设置应用访问密钥轮换提醒周期为 %d 天", days), "")
}

func credentialAudit(item *model.OSSApplicationCredential, actor audit.Actor, requestID, action, outcome, summary, key string) *model.AuditLog {
	data, _ := json.Marshal(map[string]string{"bucket": item.Bucket, "prefix": item.Prefix, "region": item.Region, "key_id": key, "ram_user": item.RAMName})
	return &model.AuditLog{Action: "cloud.oss.application_key." + action, ResourceType: "oss_application_credential", ResourceID: item.ID, TargetName: item.Application, UserID: actor.ID, ActorType: model.AuditActorUser, ActorName: actor.Name, Source: model.AuditSourceAPI, Outcome: outcome, Summary: summary, RequestID: requestID, Detail: string(data)}
}

func randomCredentialID() string {
	var random [16]byte
	_, _ = rand.Read(random[:])
	return hex.EncodeToString(random[:])
}
