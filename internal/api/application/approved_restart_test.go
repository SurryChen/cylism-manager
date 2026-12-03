package applicationapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SurryChen/cylism-ai-sdk-go/approval"
	"github.com/cylism/cylism-manager/internal/integration/aitools"
	"github.com/cylism/cylism-manager/internal/model"
	applicationservice "github.com/cylism/cylism-manager/internal/service/application"
	"github.com/cylism/cylism-manager/internal/store"
	"github.com/gin-gonic/gin"
)

type restartTestApplier struct{ applies atomic.Int32 }

func (*restartTestApplier) ValidateImageReference(context.Context, applicationservice.ReleaseSpec) error {
	return nil
}
func (*restartTestApplier) Preflight(context.Context, applicationservice.ApplicationContext, applicationservice.ReleaseSpec) error {
	return nil
}
func (a *restartTestApplier) Apply(context.Context, *applicationservice.RenderedResources) error {
	a.applies.Add(1)
	return nil
}
func (*restartTestApplier) WaitReady(context.Context, applicationservice.ApplicationContext, applicationservice.ReleaseSpec) error {
	return nil
}

func (*restartTestApplier) SyncApplicationEndpoints(context.Context, applicationservice.ApplicationContext, []model.ApplicationEndpoint, int32) error {
	return nil
}

func TestAIRestartRequiresMatchingApprovalAndCreatesOneRelease(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := store.New(filepath.Join(t.TempDir(), "manager.db"))
	if err != nil {
		t.Fatal(err)
	}
	app := createApplicationForReleaseRuntimeTest(t, db)
	const image = "ghcr.io/example/browser:fixture"
	spec, _ := json.Marshal(applicationservice.ReleaseSpec{
		Image: "ghcr.io/example/browser", ContainerPort: 8080, Replicas: 2,
		Resources: applicationservice.ResourceSpec{RequestsCPU: "100m", RequestsMemory: "128Mi", LimitsCPU: "500m", LimitsMemory: "512Mi"},
		Service:   applicationservice.ServiceSpec{Port: 80, TargetPort: 8080},
		Migration: &applicationservice.MigrationSpec{Enabled: true},
	})
	template := &model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "prod", Enabled: true, Spec: string(spec)}
	if err := db.CreateApplicationDeploymentTemplate(template, true); err != nil {
		t.Fatal(err)
	}
	base := &model.Release{ApplicationID: app.ID, Sequence: 1, Version: "fixture", Image: image, Status: model.ReleaseStatusSucceeded, DesiredSpec: "{}"}
	if err := db.CreateRelease(base); err != nil {
		t.Fatal(err)
	}
	applier := &restartTestApplier{}
	h := newTestApplicationHandler(db, nil, nil)
	h.workflow = applicationservice.NewReleaseWorkflow(db, nil, applier)
	tools := aitools.New(db, make([]byte, 32))
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const issuer, source = "https://ai.example.test", "manager"
	key := strings.Repeat("i", 32)
	config := aitools.SettingsInput{
		Settings: aitools.Settings{BaseURL: issuer, Source: source, Enabled: true, ApplicationIDs: []uint{app.ID, app.ID + 1},
			RestartApplicationIDs: []uint{app.ID}, ApprovalPublicKey: base64.RawURLEncoding.EncodeToString(public)},
		PublishKey: strings.Repeat("p", 32), InvokeKey: key,
	}
	if _, err := tools.Save(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST(aitools.InvokePath, h.AIToolHandler(tools))
	send := func(body []byte, preview, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, aitools.InvokePath, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		if preview != "" {
			req.Header.Set(approval.PreviewHeader, preview)
		}
		if token != "" {
			req.Header.Set(approval.Header, token)
		}
		return serve(router, req)
	}
	restart, _ := json.Marshal(approval.Request{Name: aitools.AppRestart, Version: 1, Arguments: json.RawMessage(fmt.Sprintf(`{"application_id":%d}`, app.ID))})
	checkStatus := func(response *httptest.ResponseRecorder, code int) {
		t.Helper()
		if response.Code != code {
			t.Fatalf("HTTP %d want %d: %s", response.Code, code, response.Body.String())
		}
	}
	checkStatus(send(restart, "", ""), http.StatusForbidden)
	checkStatus(send(restart, "", "approved:true"), http.StatusForbidden)
	forged := bytes.Replace(restart, []byte(`"arguments":{`), []byte(`"arguments":{"approved":true,`), 1)
	checkStatus(send(forged, "", ""), http.StatusBadRequest)
	other := bytes.Replace(restart, []byte(fmt.Sprintf(":%d}", app.ID)), []byte(fmt.Sprintf(":%d}", app.ID+1)), 1)
	checkStatus(send(other, "1", ""), http.StatusForbidden)
	getPreview := func() approval.Preview {
		t.Helper()
		response := send(restart, "1", "")
		checkStatus(response, http.StatusOK)
		var preview approval.Preview
		if json.Unmarshal(response.Body.Bytes(), &preview) != nil || !preview.Valid() || !strings.Contains(response.Body.String(), image) {
			t.Fatalf("unexpected preview: %s", response.Body.String())
		}
		return preview
	}
	sign := func(binding string) string {
		t.Helper()
		now := time.Now()
		token, err := approval.Sign(private, approval.Claims{
			Issuer: issuer, Audience: source, Tool: aitools.AppRestart, Version: 1, OperationID: "fixture-op",
			RunID: "fixture-run", Approver: "account-reviewer", BodySHA256: approval.Digest(restart), PreviewBinding: binding,
			IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Minute).Unix(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	stale := sign(getPreview().Binding)
	expectedRevision := template.Revision + 1
	if err := db.UpdateApplicationDeploymentTemplateIfRevision(template, template.Revision); err != nil {
		t.Fatal(err)
	}
	checkStatus(send(restart, "", stale), http.StatusConflict)
	if releases, err := db.ListReleases(app.ID); err != nil || len(releases) != 1 || applier.applies.Load() != 0 {
		t.Fatal("unapproved requests created a release")
	}
	token := sign(getPreview().Binding)
	checkStatus(send(append(append([]byte{}, restart...), ' '), "", token), http.StatusForbidden)
	checkStatus(send(restart, "1", token), http.StatusBadRequest)

	var calls sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 4)
	for range 4 {
		calls.Add(1)
		go func() { defer calls.Done(); responses <- send(restart, "", token) }()
	}
	calls.Wait()
	close(responses)
	var id uint
	for response := range responses {
		checkStatus(response, http.StatusAccepted)
		var result struct {
			ReleaseID uint `json:"release_id"`
		}
		if json.Unmarshal(response.Body.Bytes(), &result) != nil || result.ReleaseID <= base.ID || id != 0 && result.ReleaseID != id {
			t.Fatalf("different release for same approval: %s", response.Body.String())
		}
		id = result.ReleaseID
	}
	until := time.Now().Add(3 * time.Second)
	for {
		release, err := db.GetRelease(id)
		if err != nil {
			t.Fatal(err)
		}
		if release.Status == model.ReleaseStatusSucceeded {
			if release.TemplateRevision != expectedRevision || release.AIOperationKey == nil ||
				!strings.Contains(release.AIApprovalAudit, "account-reviewer") || strings.Contains(release.DesiredSpec, "migration") {
				t.Fatalf("wrong restart provenance or migration: %+v", release)
			}
			break
		}
		if release.Status == model.ReleaseStatusFailed || time.Now().After(until) {
			t.Fatalf("restart stopped at %s: %+v", release.Status, release.Operations)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if items, err := db.ListReleases(app.ID); err != nil || len(items) != 2 || applier.applies.Load() != 1 {
		t.Fatalf("replayed approval created duplicates: releases=%d applies=%d err=%v", len(items), applier.applies.Load(), err)
	}
	checkStatus(send(restart, "", token), http.StatusAccepted)
	detail := func(appID uint) []byte {
		body, _ := json.Marshal(approval.Request{Name: aitools.ReleaseStatus, Version: 1,
			Arguments: json.RawMessage(fmt.Sprintf(`{"application_id":%d,"release_id":%d}`, appID, id))})
		return body
	}
	checkStatus(send(detail(app.ID), "", ""), http.StatusOK)
	checkStatus(send(detail(app.ID+1), "", ""), http.StatusNotFound)

	config.Revision, config.RestartApplicationIDs = 1, nil
	if _, err := tools.Save(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	checkStatus(send(restart, "", token), http.StatusForbidden)
}
