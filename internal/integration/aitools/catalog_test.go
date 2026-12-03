package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
	"github.com/cylism/cylism-manager/internal/store"
)

func TestPublishSendsReadOnlyCatalog(t *testing.T) {
	key := strings.Repeat("p", 44)
	invoker := strings.Repeat("i", 44)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/ai/v1/tool-sources/manager/catalog" ||
			r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("incorrect catalog request")
		}
		var manifest struct {
			Tools []ai.RegisteredTool `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&manifest); err != nil {
			t.Error(err)
		}
		expected := map[string]string{AppStatus: "应用运行状态", AppPods: "应用 Pod 查询", AppReleases: "应用发布记录", ReleaseStatus: "查询发布状态"}
		for _, tool := range manifest.Tools {
			if expected[tool.Name] == "" || tool.Access != "read" || tool.Version != 1 {
				t.Errorf("unexpected tool registration: %+v", tool)
			}
			var schema struct {
				Title      string `json:"title"`
				Properties map[string]struct {
					Description string `json:"description"`
				} `json:"properties"`
				Examples []map[string]uint `json:"examples"`
			}
			if err := json.Unmarshal(tool.InputSchema, &schema); err != nil ||
				schema.Title != expected[tool.Name] ||
				!strings.Contains(schema.Properties["application_id"].Description, "/applications/") ||
				len(schema.Examples) != 1 || schema.Examples[0]["application_id"] != 27 {
				t.Errorf("missing catalog documentation for %q", tool.Name)
			}
			delete(expected, tool.Name)
		}
		if len(expected) != 0 {
			t.Errorf("missing tools: %v", expected)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	db, err := store.New(filepath.Join(t.TempDir(), "manager.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	service := New(db, make([]byte, 32))
	service.client = server.Client()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Run(ctx)
	}()
	defer func() { cancel(); <-done }()
	input := SettingsInput{
		Settings:   Settings{BaseURL: server.URL, Source: "manager", ApplicationIDs: []uint{27}, Enabled: true},
		PublishKey: key, InvokeKey: invoker,
	}
	if _, err := service.Save(ctx, input); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Save(ctx, input); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected stale settings conflict, got %v", err)
	}
	raw, err := db.LoadAIToolSettings(ctx)
	if err != nil || strings.Contains(raw, key) || strings.Contains(raw, invoker) {
		t.Fatal("tool settings must persist credentials without plaintext")
	}

	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		view, err := service.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if view.SyncStatus == "synced" {
			break
		}
		select {
		case <-timeout.C:
			t.Fatal("configuring a running service did not publish the catalog")
		case <-ticker.C:
		}
	}
	restarted := New(db, make([]byte, 32))
	scope, allowed, err := restarted.Authenticate(ctx, "Bearer "+invoker)
	if err != nil || !allowed || !scope.Allows(27) || scope.Allows(20) {
		t.Fatal("restarted service did not load the authorized scope")
	}
}
