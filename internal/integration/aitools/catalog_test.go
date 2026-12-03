package aitools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
)

func TestPublishSendsReadOnlyCatalog(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/ai/v1/tool-sources/manager/catalog" ||
			r.Header.Get("Authorization") != "Bearer fixture-publisher" {
			t.Error("incorrect catalog request")
		}
		var manifest struct {
			Tools []ai.RegisteredTool `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&manifest); err != nil {
			t.Error(err)
		}
		expected := map[string]bool{AppStatus: true, AppPods: true, AppReleases: true}
		for _, tool := range manifest.Tools {
			if !expected[tool.Name] || tool.Access != "read" || tool.Version != 1 {
				t.Errorf("unexpected tool registration: %+v", tool)
			}
			delete(expected, tool.Name)
		}
		if len(expected) != 0 {
			t.Errorf("missing tools: %v", expected)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	publisher, err := ai.NewToolPublisher(ai.ToolPublisherConfig{
		BaseURL: server.URL, Source: "manager", PublishKey: "fixture-publisher", HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{publisher: publisher}
	if err := cfg.Publish(t.Context()); err != nil {
		t.Fatal(err)
	}
}
