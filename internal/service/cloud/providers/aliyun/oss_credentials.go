package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ram"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/sts"
	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/cylism/cylism-manager/internal/model"
	cloudservice "github.com/cylism/cylism-manager/internal/service/cloud"
)

type credentialRAMClient interface {
	ramPolicyClient
	GetUser(*ram.GetUserRequest) (*ram.GetUserResponse, error)
	CreateUser(*ram.CreateUserRequest) (*ram.CreateUserResponse, error)
	GetPolicy(*ram.GetPolicyRequest) (*ram.GetPolicyResponse, error)
	CreatePolicy(*ram.CreatePolicyRequest) (*ram.CreatePolicyResponse, error)
	AttachPolicyToUser(*ram.AttachPolicyToUserRequest) (*ram.AttachPolicyToUserResponse, error)
	ListAccessKeys(*ram.ListAccessKeysRequest) (*ram.ListAccessKeysResponse, error)
	CreateAccessKey(*ram.CreateAccessKeyRequest) (*ram.CreateAccessKeyResponse, error)
	UpdateAccessKey(*ram.UpdateAccessKeyRequest) (*ram.UpdateAccessKeyResponse, error)
	DeleteAccessKey(*ram.DeleteAccessKeyRequest) (*ram.DeleteAccessKeyResponse, error)
}

// The SDK returns raw provider messages and may include request data. Only emit known operations and identifier-shaped diagnostics.
func credentialError(step string, err error) error {
	var coded interface{ ErrorCode() string }
	var requested interface{ RequestId() string }
	var storage oss.ServiceError
	var code, requestID string
	if errors.As(err, &coded) {
		code = coded.ErrorCode()
	}
	if errors.As(err, &requested) {
		requestID = requested.RequestId()
	}
	if errors.As(err, &storage) {
		code, requestID = storage.Code, storage.RequestID
	}
	message := step + " 失败，请检查云连接的权限或网络"
	if aliyunDiagnosticID.MatchString(code) {
		message += " · " + code
	}
	if aliyunDiagnosticID.MatchString(requestID) {
		message += " · RequestId " + requestID
	}
	return errors.New(message)
}

func credentialRAMCall[T any](ctx context.Context, req requests.AcsRequest, step string, call func() (T, error)) (T, error) {
	var empty T
	if err := ctx.Err(); err != nil {
		return empty, errors.New(step + " 已取消或超时")
	}
	req.SetConnectTimeout(2 * time.Second)
	req.SetReadTimeout(5 * time.Second)
	result, err := call()
	if err != nil {
		return result, credentialError(step, err)
	}
	return result, nil
}

func (p *aliyunProvider) CredentialAccount(ctx context.Context) (string, error) {
	req := sts.CreateGetCallerIdentityRequest()
	result, err := credentialRAMCall(ctx, req, "sts:GetCallerIdentity", func() (*sts.GetCallerIdentityResponse, error) { return p.caller.GetCallerIdentity(req) })
	if err != nil {
		return "", err
	}
	if _, err := strconv.ParseUint(result.AccountId, 10, 64); err != nil || result.AccountId == "0" {
		return "", errors.New("无法确认阿里云账号")
	}
	return result.AccountId, nil
}

func (p *aliyunProvider) InspectCredentialBucket(ctx context.Context, bucket, region string) (cloudservice.OSSCredentialBucket, error) {
	account, err := p.CredentialAccount(ctx)
	if err != nil {
		return cloudservice.OSSCredentialBucket{}, err
	}
	if err := p.SetStorageRegion(region); err != nil {
		return cloudservice.OSSCredentialBucket{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	result, err := p.oss.GetBucketInfo(bucket, oss.WithContext(ctx))
	if err != nil {
		return cloudservice.OSSCredentialBucket{}, credentialError("oss:GetBucketInfo", err)
	}
	info := result.BucketInfo
	if info.Name != bucket || info.Owner.ID != account {
		return cloudservice.OSSCredentialBucket{}, errors.New("Bucket 不属于当前阿里云账号")
	}
	if info.SseRule.KMSMasterKeyID != "" {
		return cloudservice.OSSCredentialBucket{}, errors.New("此 Bucket 使用自定义 KMS 密钥，需要额外的 KMS 权限，请改用专用 Bucket")
	}
	return cloudservice.OSSCredentialBucket{Account: account, Region: bucketRegion("", info.Location), ACL: info.ACL, Versioning: info.Versioning}, nil
}

func (p *aliyunProvider) EnsureCredentialUser(ctx context.Context, name, marker, expectedID string) (string, error) {
	c := p.ram.(credentialRAMClient)
	req := ram.CreateGetUserRequest()
	req.UserName = name
	missing := false
	result, err := credentialRAMCall(ctx, req, "ram:GetUser", func() (*ram.GetUserResponse, error) {
		result, err := c.GetUser(req)
		missing = isMissingRAMEntity(err)
		return result, err
	})
	if missing && expectedID == "" {
		create := ram.CreateCreateUserRequest()
		create.UserName, create.Comments = name, marker
		made, err := credentialRAMCall(ctx, create, "ram:CreateUser", func() (*ram.CreateUserResponse, error) { return c.CreateUser(create) })
		if err != nil {
			return "", err
		}
		if made.User.UserName != name || made.User.UserId == "" {
			return "", errors.New("无法确认新建 RAM 用户的身份")
		}
		return made.User.UserId, nil
	}
	if err != nil {
		return "", err
	}
	if result.User.UserName != name || result.User.Comments != marker || result.User.UserId == "" || expectedID != "" && result.User.UserId != expectedID {
		return "", errors.New("无法确认同名 RAM 用户归属，请在阿里云控制台核实")
	}
	return result.User.UserId, nil
}

func isMissingRAMEntity(err error) bool {
	var coded interface{ ErrorCode() string }
	if !errors.As(err, &coded) {
		return false
	}
	switch coded.ErrorCode() {
	case "EntityNotExist.User", "EntityNotExist.Policy", "NoSuchEntity", "EntityNotExist":
		return true
	}
	return false
}

func (p *aliyunProvider) EnsureCredentialPolicy(ctx context.Context, name, marker, document string) error {
	c := p.ram.(credentialRAMClient)
	req := ram.CreateGetPolicyRequest()
	req.PolicyName, req.PolicyType = name, "Custom"
	missing := false
	current, err := credentialRAMCall(ctx, req, "ram:GetPolicy", func() (*ram.GetPolicyResponse, error) {
		result, err := c.GetPolicy(req)
		missing = isMissingRAMEntity(err)
		return result, err
	})
	if missing {
		create := ram.CreateCreatePolicyRequest()
		create.PolicyName, create.Description, create.PolicyDocument = name, marker, document
		_, err := credentialRAMCall(ctx, create, "ram:CreatePolicy", func() (*ram.CreatePolicyResponse, error) { return c.CreatePolicy(create) })
		return err
	}
	if err != nil {
		return err
	}
	var want, got any
	if current.Policy.PolicyName != name || current.Policy.Description != marker || json.Unmarshal([]byte(document), &want) != nil || json.Unmarshal([]byte(current.DefaultPolicyVersion.PolicyDocument), &got) != nil || !reflect.DeepEqual(want, got) {
		return errors.New("同名 RAM 策略的归属或授权范围不符，请在阿里云控制台核实")
	}
	return nil
}

func (p *aliyunProvider) EnsureCredentialAttachment(ctx context.Context, name string) error {
	c := p.ram.(credentialRAMClient)
	groups := ram.CreateListGroupsForUserRequest()
	groups.UserName = name
	list, err := credentialRAMCall(ctx, groups, "ram:ListGroupsForUser", func() (*ram.ListGroupsForUserResponse, error) { return c.ListGroupsForUser(groups) })
	if err != nil {
		return err
	}
	policies := ram.CreateListPoliciesForUserRequest()
	policies.UserName = name
	result, err := credentialRAMCall(ctx, policies, "ram:ListPoliciesForUser", func() (*ram.ListPoliciesForUserResponse, error) { return c.ListPoliciesForUser(policies) })
	if err != nil {
		return err
	}
	assigned := result.Policies.Policy
	if len(list.Groups.Group) > 0 || len(assigned) > 1 || len(assigned) == 1 && (assigned[0].PolicyName != name || assigned[0].PolicyType != "Custom") {
		return errors.New("RAM 用户存在额外权限，请在阿里云控制台核实")
	}
	if len(assigned) == 1 {
		return nil
	}
	req := ram.CreateAttachPolicyToUserRequest()
	req.UserName, req.PolicyName, req.PolicyType = name, name, "Custom"
	_, err = credentialRAMCall(ctx, req, "ram:AttachPolicyToUser", func() (*ram.AttachPolicyToUserResponse, error) { return c.AttachPolicyToUser(req) })
	return err
}

func (p *aliyunProvider) ListCredentialKeys(ctx context.Context, name string) ([]model.OSSCredentialKey, error) {
	c := p.ram.(credentialRAMClient)
	req := ram.CreateListAccessKeysRequest()
	req.UserName = name
	result, err := credentialRAMCall(ctx, req, "ram:ListAccessKeys", func() (*ram.ListAccessKeysResponse, error) { return c.ListAccessKeys(req) })
	if err != nil {
		return nil, err
	}
	keys := []model.OSSCredentialKey{}
	for _, key := range result.AccessKeys.AccessKey {
		if !aliyunDiagnosticID.MatchString(key.AccessKeyId) {
			return nil, errors.New("阿里云返回的密钥 ID 无效")
		}
		status := "active"
		switch key.Status {
		case "Inactive":
			status = "inactive"
		case "Active":
		default:
			return nil, fmt.Errorf("无法确认密钥 %s 的状态", key.AccessKeyId)
		}
		keys = append(keys, model.OSSCredentialKey{ID: key.AccessKeyId, Status: status})
	}
	return keys, nil
}

func (p *aliyunProvider) CreateCredentialKey(ctx context.Context, name string) (cloudservice.OSSIssuedKey, error) {
	c := p.ram.(credentialRAMClient)
	req := ram.CreateCreateAccessKeyRequest()
	req.UserName = name
	result, err := credentialRAMCall(ctx, req, "ram:CreateAccessKey", func() (*ram.CreateAccessKeyResponse, error) { return c.CreateAccessKey(req) })
	if result == nil || !aliyunDiagnosticID.MatchString(result.AccessKey.AccessKeyId) {
		return cloudservice.OSSIssuedKey{}, err
	}
	return cloudservice.OSSIssuedKey{ID: result.AccessKey.AccessKeyId, Secret: result.AccessKey.AccessKeySecret}, err
}

func (p *aliyunProvider) DisableCredentialKey(ctx context.Context, name, id string) error {
	c := p.ram.(credentialRAMClient)
	req := ram.CreateUpdateAccessKeyRequest()
	req.UserName, req.UserAccessKeyId, req.Status = name, id, "Inactive"
	_, err := credentialRAMCall(ctx, req, "ram:UpdateAccessKey", func() (*ram.UpdateAccessKeyResponse, error) { return c.UpdateAccessKey(req) })
	return err
}

func (p *aliyunProvider) DeleteCredentialKey(ctx context.Context, name, id string) error {
	c := p.ram.(credentialRAMClient)
	req := ram.CreateDeleteAccessKeyRequest()
	req.UserName, req.UserAccessKeyId = name, id
	_, err := credentialRAMCall(ctx, req, "ram:DeleteAccessKey", func() (*ram.DeleteAccessKeyResponse, error) { return c.DeleteAccessKey(req) })
	return err
}
