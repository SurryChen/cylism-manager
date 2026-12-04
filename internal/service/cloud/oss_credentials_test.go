package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/service/audit"
	"github.com/cylism/cylism-manager/internal/store"
)

type credentialProviderStub struct {
	bucket      OSSCredentialBucket
	userID      string
	policy      string
	attachError error
	issueError  error
	unknownID   bool
	keys        []model.OSSCredentialKey
	issued      int
}

func (p *credentialProviderStub) InspectCredentialBucket(context.Context, string, string) (OSSCredentialBucket, error) {
	return p.bucket, nil
}
func (p *credentialProviderStub) CredentialAccount(context.Context) (string, error) {
	return p.bucket.Account, nil
}
func (p *credentialProviderStub) EnsureCredentialUser(_ context.Context, _, _ string, expected string) (string, error) {
	if p.userID == "" {
		p.userID = "12345"
	}
	if expected != "" && expected != p.userID {
		return "", errors.New("RAM user changed")
	}
	return p.userID, nil
}
func (p *credentialProviderStub) EnsureCredentialPolicy(_ context.Context, _, _, document string) error {
	p.policy = document
	return nil
}
func (p *credentialProviderStub) EnsureCredentialAttachment(context.Context, string) error {
	return p.attachError
}
func (p *credentialProviderStub) ListCredentialKeys(context.Context, string) ([]model.OSSCredentialKey, error) {
	return append([]model.OSSCredentialKey(nil), p.keys...), nil
}
func (p *credentialProviderStub) CreateCredentialKey(context.Context, string) (OSSIssuedKey, error) {
	p.issued++
	id := fmt.Sprintf("key-%d", p.issued)
	p.keys = append(p.keys, model.OSSCredentialKey{ID: id, Status: "active"})
	if p.unknownID {
		return OSSIssuedKey{}, p.issueError
	}
	return OSSIssuedKey{ID: id, Secret: "one-time-test-secret"}, p.issueError
}
func (p *credentialProviderStub) DisableCredentialKey(_ context.Context, _, key string) error {
	for i := range p.keys {
		if p.keys[i].ID == key {
			p.keys[i].Status = "inactive"
			return nil
		}
	}
	return errors.New("key not found")
}

func (p *credentialProviderStub) DeleteCredentialKey(_ context.Context, _, id string) error {
	for i, key := range p.keys {
		if key.ID == id {
			p.keys = append(p.keys[:i], p.keys[i+1:]...)
			return nil
		}
	}
	return errors.New("key not found")
}

const credentialTestBucket = "private-assets"

func setupOSSCredentialTest(t *testing.T) (*OSSCredentialService, *store.Store, *credentialProviderStub, uint, OSSCredentialInput) {
	t.Helper()
	repo, err := store.New(filepath.Join(t.TempDir(), "manager.db"))
	if err != nil {
		t.Fatal(err)
	}
	ram := &credentialProviderStub{bucket: OSSCredentialBucket{Account: "123456789", Region: "cn-hangzhou", ACL: "private", Versioning: "Suspended"}}
	cloud := NewService(repo, []byte("0123456789abcdef0123456789abcdef"), ProviderRegistry{
		"aliyun": func(string, string) (Provider, error) { return ram, nil },
	})
	// Isolate the credential test from unrelated provider capabilities used by SaveConnection.
	connection := &model.CloudConnection{Name: "aliyun", Provider: "aliyun"}
	cloud.providers["aliyun"] = func(string, string) (Provider, error) {
		return struct {
			*fakeProvider
			*credentialProviderStub
		}{&fakeProvider{}, ram}, nil
	}
	config := "{}"
	if err := cloud.SaveConnection(connection, &config); err != nil {
		t.Fatal(err)
	}
	versioned := true
	input := OSSCredentialInput{Application: "Cylism AI", Prefix: "cylism-ai/", Account: ram.bucket.Account, Versioned: &versioned}
	return NewOSSCredentialService(cloud, repo), repo, ram, connection.ID, input
}

func credentialRecord(t *testing.T, service *OSSCredentialService, connection uint) model.OSSApplicationCredential {
	t.Helper()
	items, err := service.List(connection, credentialTestBucket)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected a single credential record, got %d: %v", len(items), err)
	}
	return items[0]
}

func TestOSSCredentialScopeAndRotation(t *testing.T) {
	service, repo, ram, conn, input := setupOSSCredentialTest(t)
	ctx := context.Background()
	actor := audit.Actor{ID: 2, Name: "admin"}
	for _, prefix := range []string{"", "/", "cylism*", "ai//images/", "ai/../images", "a?"} {
		if _, err := service.Preview(ctx, conn, credentialTestBucket, ram.bucket.Region, OSSCredentialInput{Application: "AI", Prefix: prefix}); err == nil {
			t.Fatalf("accepted invalid prefix %q", prefix)
		}
	}
	scope, err := service.Preview(ctx, conn, credentialTestBucket, ram.bucket.Region, input)
	if err != nil || scope.Resource != "acs:oss:*:123456789:private-assets/cylism-ai/*" || strings.Join(scope.Actions, ",") != "oss:GetObject,oss:PutObject,oss:DeleteObject,oss:DeleteObjectVersion" {
		t.Fatalf("unexpected authorization scope: %+v, %v", scope, err)
	}
	first, err := service.Create(ctx, conn, credentialTestBucket, ram.bucket.Region, input, actor, "first")
	if err != nil || first.Secret == "" || !strings.Contains(ram.policy, scope.Resource) {
		t.Fatalf("issue failed: %v", err)
	}
	item := credentialRecord(t, service, conn)
	second, err := service.Issue(ctx, conn, credentialTestBucket, item.ID, actor, "rotate")
	if err != nil || second.ID == first.ID || ram.keys[0].Status != "active" {
		t.Fatalf("rotation changed the original key: %v", err)
	}
	if err := service.Disable(ctx, conn, credentialTestBucket, item.ID, first.ID, actor, "disable"); err != nil || ram.keys[0].Status != "inactive" || ram.keys[1].Status != "active" {
		t.Fatalf("failed to disable only the original key: %v", err)
	}
	if _, err := service.Issue(ctx, conn, credentialTestBucket, item.ID, actor, "full"); err == nil || !strings.Contains(err.Error(), "名额") {
		t.Fatalf("expected quota error: %v", err)
	}
	if err := service.DeleteKey(ctx, conn, credentialTestBucket, item.ID, second.ID, actor, "reject-active"); err == nil || len(ram.keys) != 2 {
		t.Fatalf("active key deletion must fail: %v", err)
	}
	if err := service.DeleteKey(ctx, conn, credentialTestBucket, item.ID, "unknown-key", actor, "reject-unknown"); err == nil || len(ram.keys) != 2 {
		t.Fatalf("unregistered key deletion must fail: %v", err)
	}
	if err := service.DeleteKey(ctx, conn, credentialTestBucket, item.ID, first.ID, actor, "delete"); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteKey(ctx, conn, credentialTestBucket, item.ID, first.ID, actor, "retry-delete"); err != nil || len(ram.keys) != 1 || ram.keys[0].ID != second.ID {
		t.Fatalf("deletion retry changed another key: %v", err)
	}
	if _, err := service.Issue(ctx, conn, credentialTestBucket, item.ID, actor, "rotate-again"); err != nil {
		t.Fatal(err)
	}
	item = credentialRecord(t, service, conn)
	if item.PendingIssue != nil || item.UnresolvedKeyID != "" || item.Keys[0].Status != "deleted" || item.Keys[1].Status != "active" || item.Keys[2].Status != "active" {
		t.Fatalf("incorrect reconciled state: %+v", item)
	}
	if err := service.SetRotationReminder(conn, item.Bucket, item.ID, 90, actor, "set-reminder"); err != nil {
		t.Fatal(err)
	}
	if got := credentialRecord(t, service, conn).RotationDays; got != 90 {
		t.Fatalf("rotation days = %d, want 90", got)
	}
	if err := service.SetRotationReminder(conn, item.Bucket, item.ID, 0, actor, "clear-reminder"); err != nil {
		t.Fatal(err)
	}
	if got := credentialRecord(t, service, conn).RotationDays; got != 0 {
		t.Fatalf("rotation reminders did not turn off: %d", got)
	}
	var events []model.AuditLog
	if err := repo.DB().Where("resource_type = ?", "oss_application_credential").Find(&events).Error; err != nil || len(events) == 0 {
		t.Fatalf("missing audit entries: %v", err)
	}
	serialized, err := json.Marshal([]any{item, events})
	if err != nil || strings.Contains(string(serialized), first.Secret) {
		t.Fatal("key secret appeared in stored records or audit")
	}
}

func TestOSSCredentialResumesAfterAttachmentAndIssueFailures(t *testing.T) {
	service, _, ram, conn, input := setupOSSCredentialTest(t)
	ctx := context.Background()
	actor := audit.Actor{ID: 2}
	ram.attachError = errors.New("ram:AttachPolicyToUser failed")
	if _, err := service.Create(ctx, conn, credentialTestBucket, ram.bucket.Region, input, actor, "initial"); !errors.Is(err, ram.attachError) {
		t.Fatalf("expected failed step: %v", err)
	}
	item := credentialRecord(t, service, conn)
	if !item.Steps.User || !item.Steps.Policy || item.Steps.Attached || item.LastError == "" || ram.issued != 0 {
		t.Fatalf("partial progress not recorded: %+v", item)
	}
	if _, err := service.Create(ctx, conn, credentialTestBucket, ram.bucket.Region, input, actor, "duplicate"); !errors.Is(err, ErrOSSScopeExists) {
		t.Fatalf("expected existing record error: %v", err)
	}
	ram.attachError = nil
	ram.issueError = errors.New("ram:CreateAccessKey failed after creation")
	if result, err := service.Issue(ctx, conn, credentialTestBucket, item.ID, actor, "partial"); !errors.Is(err, ram.issueError) || result.Secret != "" {
		t.Fatalf("expected recoverable issue failure: %v", err)
	}
	item = credentialRecord(t, service, conn)
	if item.PendingIssue == nil || item.UnresolvedKeyID != "key-1" || !item.Steps.Attached {
		t.Fatalf("missing issue reconciliation data: %+v", item)
	}
	ram.issueError = nil
	if _, err := service.Issue(ctx, conn, credentialTestBucket, item.ID, actor, "retry"); err != nil || ram.keys[0].Status != "inactive" || ram.issued != 2 {
		t.Fatalf("failed to reconcile known orphan and retry: %v", err)
	}
}

func TestOSSCredentialRefusesUnknownKeyOrChangedIdentity(t *testing.T) {
	service, repo, ram, conn, input := setupOSSCredentialTest(t)
	ctx := context.Background()
	actor := audit.Actor{ID: 2}
	ram.unknownID = true
	ram.issueError = errors.New("ram:CreateAccessKey timed out")
	if _, err := service.Create(ctx, conn, credentialTestBucket, ram.bucket.Region, input, actor, "initial"); !errors.Is(err, ram.issueError) {
		t.Fatalf("expected provider timeout: %v", err)
	}
	item := credentialRecord(t, service, conn)
	now := time.Now()
	if _, err := repo.LeaseOSSCredential(conn, item.Bucket, item.ID, "other", now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(ctx, conn, item.Bucket, item.ID, actor, "parallel"); !errors.Is(err, model.ErrOSSCredentialBusy) {
		t.Fatalf("concurrent issue was not blocked: %v", err)
	}
	if err := repo.ReleaseOSSCredential(item.ID, "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Issue(ctx, conn, item.Bucket, item.ID, actor, "unknown"); err == nil || !strings.Contains(err.Error(), "未登记") || ram.keys[0].Status != "active" {
		t.Fatalf("unregistered key was not left for review: %v", err)
	}
	ram.bucket.Account = "98765"
	if _, err := service.Issue(ctx, conn, item.Bucket, item.ID, actor, "changed-account"); err == nil || !strings.Contains(err.Error(), "归属") {
		t.Fatalf("account change not rejected: %v", err)
	}
	ram.bucket.Account, ram.userID = input.Account, "replaced"
	if _, err := service.Issue(ctx, conn, item.Bucket, item.ID, actor, "changed-user"); err == nil || !strings.Contains(err.Error(), "RAM user changed") || ram.issued != 1 {
		t.Fatalf("RAM identity change not rejected: %v", err)
	}
}

func TestOSSCredentialDoesNotDeliverKeyWhenAuditWriteFails(t *testing.T) {
	service, repo, ram, conn, input := setupOSSCredentialTest(t)
	ctx := context.Background()
	actor := audit.Actor{ID: 2}
	if err := repo.DB().Exec(fmt.Sprintf("CREATE TRIGGER fail_credential_audit BEFORE INSERT ON audit_logs WHEN NEW.outcome = '%s' BEGIN SELECT RAISE(ABORT, 'audit unavailable'); END", model.AuditOutcomeSucceeded)).Error; err != nil {
		t.Fatal(err)
	}
	key, err := service.Create(ctx, conn, credentialTestBucket, ram.bucket.Region, input, actor, "audit-failure")
	if !errors.Is(err, ErrOSSCredentialStorage) || key != (OSSIssuedKey{}) {
		t.Fatalf("unexpected issue result: %+v, %v", key, err)
	}
	item := credentialRecord(t, service, conn)
	if len(item.Keys) != 0 || item.PendingIssue == nil || item.UnresolvedKeyID != "key-1" {
		t.Fatalf("missing pending record after audit failure: %+v", item)
	}
	if err := repo.DB().Exec("DROP TRIGGER fail_credential_audit").Error; err != nil {
		t.Fatal(err)
	}
	key, err = service.Issue(ctx, conn, item.Bucket, item.ID, actor, "audit-recovery")
	if err != nil || key.ID != "key-2" || ram.keys[0].Status != "inactive" {
		t.Fatalf("could not recover the failed issue: %v", err)
	}
}
