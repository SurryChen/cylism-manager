package aitools

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
)

const InvokePath = "/api/integrations/cylism-ai/v1/invoke"

const (
	AppStatus   = "application_status"
	AppPods     = "application_pods"
	AppReleases = "application_releases"
	Version     = 1
)

type Config struct {
	publisher    *ai.ToolPublisher
	invokeHash   [32]byte
	applications map[uint]bool
}

var validKey = regexp.MustCompile("^[A-Za-z0-9_-]{32,128}$")

func Load(path string) (*Config, error) {
	if path == "" {
		return nil, nil
	}
	var spec struct {
		BaseURL        string `json:"base_url"`
		Source         string `json:"source"`
		PublishKeyFile string `json:"publish_key_file"`
		InvokeKeyFile  string `json:"invoke_key_file"`
		ApplicationIDs []uint `json:"application_ids"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 64<<10 || json.Unmarshal(raw, &spec) != nil {
		return nil, errors.New("invalid Cylism AI tool configuration")
	}
	base, err := url.Parse(spec.BaseURL)
	if err != nil || base.Scheme != "https" {
		return nil, errors.New("Cylism AI tool configuration needs an HTTPS origin")
	}
	publishKey, pubErr := readKey(spec.PublishKeyFile)
	invokeKey, invErr := readKey(spec.InvokeKeyFile)
	if pubErr != nil || invErr != nil || publishKey == invokeKey {
		return nil, errors.New("Cylism AI requires separate publish and invoke secret files")
	}
	if len(spec.ApplicationIDs) == 0 {
		return nil, errors.New("Cylism AI requires an explicit application allowlist")
	}
	allowed := make(map[uint]bool, len(spec.ApplicationIDs))
	for _, id := range spec.ApplicationIDs {
		if id == 0 {
			return nil, errors.New("invalid Cylism AI application ID")
		}
		allowed[id] = true
	}
	publisher, err := ai.NewToolPublisher(ai.ToolPublisherConfig{
		BaseURL: spec.BaseURL, Source: spec.Source, PublishKey: publishKey,
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	})
	if err != nil {
		return nil, err
	}
	return &Config{publisher: publisher, invokeHash: sha256.Sum256([]byte(invokeKey)), applications: allowed}, nil
}

func readKey(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 256 {
		return "", errors.New("invalid tool secret file")
	}
	raw, err := os.ReadFile(path)
	key := strings.TrimSpace(string(raw))
	if err != nil || !validKey.MatchString(key) {
		return "", errors.New("invalid tool secret")
	}
	return key, nil
}

func (c *Config) Authenticated(header string) bool {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return false
	}
	hash := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(hash[:], c.invokeHash[:]) == 1
}

func (c *Config) Allows(id uint) bool {
	return c.applications[id]
}

func catalog() []ai.RegisteredTool {
	schema := json.RawMessage(`{"type":"object","properties":{"application_id":{"type":"integer","minimum":1}},"required":["application_id"],"additionalProperties":false}`)
	return []ai.RegisteredTool{
		{Name: AppStatus, Version: Version, Description: "查询已授权 Manager 应用的运行状态、副本数及最近发布摘要", InputSchema: schema, Access: "read", TimeoutSeconds: 20},
		{Name: AppPods, Version: Version, Description: "查询已授权 Manager 应用的 Pod 状态、就绪情况、异常原因及容器重启次数", InputSchema: schema, Access: "read", TimeoutSeconds: 20},
		{Name: AppReleases, Version: Version, Description: "查询已授权 Manager 应用的最近十次发布状态", InputSchema: schema, Access: "read", TimeoutSeconds: 15},
	}
}

// Publish registers the catalog using the Cylism AI tool publishing API.
func (c *Config) Publish(ctx context.Context) error {
	return c.publisher.SyncTools(ctx, catalog())
}
