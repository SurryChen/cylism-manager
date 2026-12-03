package aitools

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
	"github.com/SurryChen/cylism-ai-sdk-go/approval"
	"github.com/cylism/cylism-manager/internal/security"
)

var (
	validKey    = regexp.MustCompile("^[A-Za-z0-9_-]{32,128}$")
	validSource = regexp.MustCompile("^[a-z][a-z0-9_]{0,23}$")
	ErrConflict = errors.New("工具集成配置已更新，请刷新后重试")
)

type InvalidInput string

func (e InvalidInput) Error() string { return string(e) }

type Repository interface {
	LoadAIToolSettings(context.Context) (string, error)
	SaveAIToolSettings(ctx context.Context, previous, value string) (bool, error)
}

type Settings struct {
	RestartApplicationIDs []uint `json:"restart_application_ids"`
	ApprovalPublicKey     string `json:"approval_public_key"`
	BaseURL               string `json:"base_url"`
	Source                string `json:"source"`
	ApplicationIDs        []uint `json:"application_ids"`
	Enabled               bool   `json:"enabled"`
	Revision              uint   `json:"revision"`
}

type SettingsInput struct {
	Settings
	PublishKey string `json:"publish_key"`
	InvokeKey  string `json:"invoke_key"`
}

type SettingsView struct {
	Settings
	SyncStatus string `json:"sync_status"`
}

type storedSettings struct {
	Settings
	PublishCipher string `json:"publish_cipher"`
	InvokeHash    string `json:"invoke_hash"`
}

type Service struct {
	repo           Repository
	key            []byte
	client         *http.Client
	wake           chan struct{}
	mu             sync.Mutex
	syncedRevision uint
	failedRevision uint
}

func New(repo Repository, key []byte) *Service {
	return &Service{
		repo: repo, key: slices.Clone(key), wake: make(chan struct{}, 1),
		client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func hashKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (s *Service) load(ctx context.Context) (storedSettings, string, error) {
	raw, err := s.repo.LoadAIToolSettings(ctx)
	if err != nil || raw == "" {
		return storedSettings{}, raw, err
	}
	var cfg storedSettings
	err = json.Unmarshal([]byte(raw), &cfg)
	return cfg, raw, err
}

func (s *Service) Settings(ctx context.Context) (SettingsView, error) {
	cfg, _, err := s.load(ctx)
	return s.view(cfg.Settings), err
}

func (s *Service) view(cfg Settings) SettingsView {
	out := SettingsView{Settings: cfg, SyncStatus: "disabled"}
	if cfg.Enabled {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch cfg.Revision {
		case s.syncedRevision:
			out.SyncStatus = "synced"
		case s.failedRevision:
			out.SyncStatus = "retrying"
		default:
			out.SyncStatus = "pending"
		}
	}
	return out
}

func (s *Service) Save(ctx context.Context, input SettingsInput) (SettingsView, error) {
	base, err := url.Parse(input.BaseURL)
	if err != nil || len(input.BaseURL) > 2048 || base.Scheme != "https" || base.Hostname() == "" ||
		base.User != nil || (base.Path != "" && base.Path != "/") || base.RawQuery != "" ||
		base.ForceQuery || strings.Contains(input.BaseURL, "#") {
		return SettingsView{}, InvalidInput("请输入 Cylism AI 的 HTTPS 站点地址")
	}
	input.BaseURL = "https://" + base.Host
	if !validSource.MatchString(input.Source) {
		return SettingsView{}, InvalidInput("来源标识须以小写字母开头，仅允许小写字母、数字和下划线，最长 24 位")
	}
	if len(input.ApplicationIDs) == 0 || len(input.ApplicationIDs) > 200 || slices.Contains(input.ApplicationIDs, 0) {
		return SettingsView{}, InvalidInput("请指定 1–200 个有效的 Manager 应用 ID")
	}
	slices.Sort(input.ApplicationIDs)
	input.ApplicationIDs = slices.Compact(input.ApplicationIDs)
	if len(input.RestartApplicationIDs) > len(input.ApplicationIDs) {
		return SettingsView{}, InvalidInput("可重启的应用必须属于已授权查询的应用")
	}
	for _, id := range input.RestartApplicationIDs {
		if !slices.Contains(input.ApplicationIDs, id) {
			return SettingsView{}, InvalidInput("可重启的应用必须属于已授权查询的应用")
		}
	}
	input.ApprovalPublicKey = strings.TrimSpace(input.ApprovalPublicKey)
	if input.ApprovalPublicKey != "" || len(input.RestartApplicationIDs) > 0 {
		if _, err := approval.ParsePublicKey(input.ApprovalPublicKey); err != nil {
			return SettingsView{}, InvalidInput("请填写 Cylism AI 工具来源的 Ed25519 审批公钥")
		}
	}
	slices.Sort(input.RestartApplicationIDs)
	input.RestartApplicationIDs = slices.Compact(input.RestartApplicationIDs)

	cfg, previous, err := s.load(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	if cfg.Revision != input.Revision {
		return SettingsView{}, ErrConflict
	}
	if (cfg.BaseURL != input.BaseURL || cfg.Source != input.Source) && (input.PublishKey == "" || input.InvokeKey == "") {
		return SettingsView{}, InvalidInput("请填写该来源的发布密钥和调用密钥")
	}
	if (input.PublishKey != "" && !validKey.MatchString(input.PublishKey)) ||
		(input.InvokeKey != "" && !validKey.MatchString(input.InvokeKey)) {
		return SettingsView{}, InvalidInput("发布密钥和调用密钥格式无效")
	}
	if input.PublishKey != "" {
		cfg.PublishCipher, err = security.Encrypt(s.key, input.PublishKey)
		if err != nil {
			return SettingsView{}, err
		}
	}
	if input.InvokeKey != "" {
		cfg.InvokeHash = hashKey(input.InvokeKey)
	}
	publishKey, err := security.Decrypt(s.key, cfg.PublishCipher)
	if err != nil {
		return SettingsView{}, err
	}
	if hashKey(publishKey) == cfg.InvokeHash {
		return SettingsView{}, InvalidInput("发布密钥和调用密钥必须不同")
	}

	cfg.Settings = input.Settings
	cfg.Revision++
	value, err := json.Marshal(cfg)
	if err != nil {
		return SettingsView{}, err
	}
	saved, err := s.repo.SaveAIToolSettings(ctx, previous, string(value))
	if err != nil {
		return SettingsView{}, err
	}
	if !saved {
		return SettingsView{}, ErrConflict
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return s.view(cfg.Settings), nil
}

type Authorization struct {
	settings       storedSettings
	settingsDigest string
}

func (s *Service) Authenticate(ctx context.Context, header string) (Authorization, bool, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || !validKey.MatchString(token) {
		return Authorization{}, false, nil
	}
	cfg, raw, err := s.load(ctx)
	if err != nil {
		return Authorization{}, false, err
	}
	if !cfg.Enabled || subtle.ConstantTimeCompare([]byte(hashKey(token)), []byte(cfg.InvokeHash)) != 1 {
		return Authorization{}, false, nil
	}
	return Authorization{settings: cfg, settingsDigest: approval.Digest([]byte(raw))}, true, nil
}

func (a Authorization) Allows(id uint) bool {
	return slices.Contains(a.settings.ApplicationIDs, id)
}

func (a Authorization) AllowsRestart(id uint) bool {
	return a.Allows(id) && a.settings.ApprovalPublicKey != "" && slices.Contains(a.settings.RestartApplicationIDs, id)
}

func (a Authorization) SettingsDigest() string { return a.settingsDigest }

func (a Authorization) VerifyApproval(token string, request approval.Request, body []byte) (approval.Claims, error) {
	key, err := approval.ParsePublicKey(a.settings.ApprovalPublicKey)
	if err != nil {
		return approval.Claims{}, err
	}
	return approval.Verify(token, key, a.settings.BaseURL, a.settings.Source, request, body, time.Now())
}

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

func (s *Service) sync(ctx context.Context) {
	cfg, _, err := s.load(ctx)
	if err != nil || s.view(cfg.Settings).SyncStatus == "synced" || !cfg.Enabled {
		return
	}
	if err := s.publish(ctx, cfg); ctx.Err() == nil {
		s.mu.Lock()
		if err == nil {
			s.syncedRevision = cfg.Revision
		} else {
			s.failedRevision = cfg.Revision
		}
		s.mu.Unlock()
	}
}

func (s *Service) publish(ctx context.Context, cfg storedSettings) error {
	if len(cfg.ApplicationIDs) == 0 {
		return errors.New("工具目录缺少授权应用")
	}
	key, err := security.Decrypt(s.key, cfg.PublishCipher)
	if err != nil {
		return err
	}
	publisher, err := ai.NewToolPublisher(ai.ToolPublisherConfig{
		BaseURL: cfg.BaseURL, Source: cfg.Source, PublishKey: key, HTTPClient: s.client,
	})
	if err != nil {
		return err
	}
	tools, err := catalog(cfg.Settings)
	if err != nil {
		return err
	}
	return publisher.SyncTools(ctx, tools)
}
