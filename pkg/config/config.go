// Package config handles loading and saving the aipanel.json configuration file.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"sync"

	"github.com/Zyling-ai/zyhive/pkg/persist"
)

// CurrentConfigVersion is the latest config schema version.
// Bump this when the config format changes; add a migration in applyMigrations().
const CurrentConfigVersion = 3

var configLocks sync.Map

func mutexForConfig(cfg *Config) *sync.RWMutex {
	value, _ := configLocks.LoadOrStore(cfg, &sync.RWMutex{})
	return value.(*sync.RWMutex)
}

// Config is the top-level configuration.
// Models/Channels/Tools/Skills are global registries; agents reference them by ID.
type Config struct {
	ConfigVersion int             `json:"configVersion,omitempty"` // schema version; 0 = pre-versioning
	Gateway       GatewayConfig   `json:"gateway"`
	Agents        AgentsConfig    `json:"agents"`
	Providers     []ProviderEntry `json:"providers,omitempty"` // API Key 注册表（每个厂商一条）
	Models        []ModelEntry    `json:"models"`              // global model registry
	Channels      []ChannelEntry  `json:"channels"`            // global channel registry
	Tools                []ToolEntry                `json:"tools"`                          // global capability registry (API keys etc.)
	Skills               []SkillEntry               `json:"skills"`                         // installed skills
	MCPServers           []MCPServerEntry           `json:"mcpServers,omitempty"`           // external MCP tool servers (stdio / Streamable HTTP)
	EnterpriseConnectors []EnterpriseConnectorEntry `json:"enterpriseConnectors,omitempty"` // zero-code ERP/CRM/OA HTTP business connectors
	Auth                 AuthConfig                 `json:"auth"`
	// ToolPolicyRaw is stored as raw JSON and interpreted by the tools package to avoid import cycles.
	ToolPolicyRaw json.RawMessage `json:"toolPolicy,omitempty"` // global tool allow/deny/profile

	// Budget — daily USD cap with hard-stop enforcement before each runner turn.
	// Disabled by default; opt-in via {"budget":{"enabled":true,...}}.
	// See pkg/budget for semantics. Stored as raw JSON to keep this struct
	// lightweight and avoid an import cycle (pkg/budget owns the schema).
	Budget BudgetConfig `json:"budget,omitempty"`

	// Throttle — provider-aware concurrency limiting for LLM calls.
	// Default kind="fixed" with GlobalMaxInflight=0 (no gating); kind="adaptive"
	// enables AIMD per-provider. See pkg/llm/throttle.go.
	Throttle ThrottleConfig `json:"throttle,omitempty"`
}

// BudgetConfig mirrors pkg/budget.Config (kept here so config users don't
// need to import pkg/budget). Wired by cmd/aipanel/main.go via NewStore.
type BudgetConfig struct {
	Enabled              bool    `json:"enabled,omitempty"`
	GlobalDailyUSD       float64 `json:"global_daily_usd,omitempty"`
	DefaultAgentDailyUSD float64 `json:"default_agent_daily_usd,omitempty"`
	WarnAtPct            int     `json:"warn_at_pct,omitempty"`
	TZ                   string  `json:"tz,omitempty"`
}

// ThrottleConfig configures pkg/llm provider throttling.
//
//	{
//	  "throttle": {
//	    "kind": "adaptive",                     # "fixed" (default, no-op) | "adaptive"
//	    "default": { "min": 1, "max": 4, "init": 2, "grow_every": 20 },
//	    "providers": {
//	      "anthropic": { "min": 1, "max": 8,  "init": 4, "grow_every": 10 },
//	      "openai":    { "min": 1, "max": 16, "init": 8, "grow_every": 10 }
//	    }
//	  }
//	}
//
// Fixed Throttle (default): no gating unless GlobalMaxInflight > 0.
// Adaptive Throttle: AIMD per-provider; halves cap on 429/503 with
// Retry-After honored, grows after consecutive successes.
type ThrottleConfig struct {
	Kind              string                            `json:"kind,omitempty"`
	GlobalMaxInflight int                               `json:"global_max_inflight,omitempty"`
	Default           ThrottleProviderConfig            `json:"default,omitempty"`
	Providers         map[string]ThrottleProviderConfig `json:"providers,omitempty"`
}

// ThrottleProviderConfig is the per-provider AIMD config (mirrors
// pkg/llm.AdaptiveConfig). Zero values fall back to the package defaults.
type ThrottleProviderConfig struct {
	Min          int `json:"min,omitempty"`
	Max          int `json:"max,omitempty"`
	Init         int `json:"init,omitempty"`
	GrowEvery    int `json:"grow_every,omitempty"`
	MaxBackoffMs int `json:"max_backoff_ms,omitempty"`
}

// ProviderEntry 代表一个大模型服务商的凭据配置。
// 一个厂商只需配置一次 APIKey，旗下所有模型共享使用。
type ProviderEntry struct {
	ID         string `json:"id"`
	Name       string `json:"name"`     // 用户自定义名称，如"我的 DeepSeek"
	Provider   string `json:"provider"` // "anthropic" | "openai" | "ollama" | ...
	APIKey     string `json:"apiKey"`
	BaseURL    string `json:"baseUrl,omitempty"`    // 留空 = 使用 provider 默认地址
	EmbedModel string `json:"embedModel,omitempty"` // 覆盖 embedding 默认模型（如 nomic-embed-text）
	Status     string `json:"status"`               // "ok" | "error" | "untested"
}

type GatewayConfig struct {
	Port      int        `json:"port"`
	Bind      string     `json:"bind"`
	PublicURL string     `json:"publicUrl,omitempty"` // e.g. "https://zyhive.example.com"
	CORS      CORSConfig `json:"cors,omitempty"`
}

// CORSConfig lists browser origins that may call the API cross-origin.
// Same-origin requests are always allowed and do not need to be listed.
type CORSConfig struct {
	AllowedOrigins []string `json:"allowedOrigins,omitempty"`
}

func (g GatewayConfig) Validate() error {
	if g.Port < 0 || g.Port > 65535 {
		return fmt.Errorf("gateway.port out of range: %d", g.Port)
	}
	switch g.Bind {
	case "", "localhost", "lan", "all":
		return nil
	default:
		if net.ParseIP(g.Bind) == nil {
			return fmt.Errorf("gateway.bind must be localhost, lan, all, or an IP address")
		}
		return nil
	}
}

// BaseURL returns the canonical server base URL (no trailing slash).
// Uses PublicURL if configured, otherwise falls back to http://localhost:PORT.
func (g *GatewayConfig) BaseURL() string {
	if g.PublicURL != "" {
		return strings.TrimRight(g.PublicURL, "/")
	}
	port := g.Port
	if port == 0 {
		port = 8080
	}
	return fmt.Sprintf("http://localhost:%d", port)
}

type AgentsConfig struct {
	Dir string `json:"dir"`
}

// ModelEntry — one configured LLM provider/model
type ModelEntry struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`             // "anthropic" | "openai" | "deepseek" | "openrouter" | "custom"
	Model         string `json:"model"`                // "claude-sonnet-4-6"
	ProviderID    string `json:"providerId,omitempty"` // 引用 ProviderEntry.ID（优先使用 provider 的 apiKey）
	APIKey        string `json:"apiKey,omitempty"`     // 兼容旧配置；新建模型用 ProviderID
	BaseURL       string `json:"baseUrl,omitempty"`    // API base URL；空 = 用 provider/default
	IsDefault     bool   `json:"isDefault"`
	Status        string `json:"status"`                  // "ok" | "error" | "untested"
	SupportsTools *bool  `json:"supportsTools,omitempty"` // nil=自动判断; true/false=手动指定
}

// ResolveCredentials 从模型或关联 provider 中取出 (apiKey, baseURL)。
// 优先级：model.ProviderID → model.APIKey（向后兼容）。
func ResolveCredentials(m *ModelEntry, providers []ProviderEntry) (apiKey, baseURL string) {
	if m.ProviderID != "" {
		for _, p := range providers {
			if p.ID == m.ProviderID {
				return p.APIKey, firstNonEmpty(m.BaseURL, p.BaseURL)
			}
		}
	}
	return m.APIKey, m.BaseURL
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// noToolPatterns 是已知不支持工具调用的模型名称关键词（子串匹配，忽略大小写）。
var noToolPatterns = []string{
	"reasoner",   // deepseek-reasoner
	"o1-mini",    // openai o1-mini
	"o1-preview", // openai o1-preview
	"o1-2024",    // openai o1 系列
}

// ModelSupportsTools 判断某个 ModelEntry 是否支持工具调用。
// 优先使用手动配置，其次按模型名自动判断。
func ModelSupportsTools(m *ModelEntry) bool {
	if m.SupportsTools != nil {
		return *m.SupportsTools
	}
	name := strings.ToLower(m.Model)
	for _, p := range noToolPatterns {
		if strings.Contains(name, p) {
			return false
		}
	}
	return true
}

// ChannelEntry — one messaging channel
type ChannelEntry struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Type    string            `json:"type"` // "telegram" | "imessage" | "whatsapp"
	Config  map[string]string `json:"config"`
	Enabled bool              `json:"enabled"`
	Status  string            `json:"status"`
}

// ToolEntry — one capability/tool API key
type ToolEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"` // "brave_search" | "elevenlabs" | "custom"
	APIKey  string `json:"apiKey"`
	BaseURL string `json:"baseUrl,omitempty"`
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
}

// SkillEntry — an installed skill
type SkillEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Path        string `json:"path"`
	Enabled     bool   `json:"enabled"`
}

// HeartbeatConfig controls the built-in heartbeat for an agent.
type HeartbeatConfig struct {
	Enabled     bool   `json:"enabled"`
	IntervalMin int    `json:"intervalMin,omitempty"` // 0 → default 30 min
	Prompt      string `json:"prompt,omitempty"`      // empty → use default heartbeat prompt
}

// MCPServerEntry defines an external Model Context Protocol (MCP) server that
// supplies dynamic tools to ZyHive agents through the unified policy/approval/audit layer.
type MCPServerEntry struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Transport      string            `json:"transport"`                // "stdio" | "http"
	Command        string            `json:"command,omitempty"`        // stdio executable
	Args           []string          `json:"args,omitempty"`           // stdio arguments
	Env            map[string]string `json:"env,omitempty"`            // explicit isolated env vars for stdio
	URL            string            `json:"url,omitempty"`            // Streamable HTTP endpoint
	Headers        map[string]string `json:"headers,omitempty"`        // custom HTTP headers (e.g. Authorization)
	AllowLocalhost bool              `json:"allowLocalhost,omitempty"` // explicit opt-in for local HTTP MCP servers
	TimeoutSec     int               `json:"timeoutSec,omitempty"`     // per-call timeout (default 30s)
	Enabled        bool              `json:"enabled"`
	Status         string            `json:"status,omitempty"` // "ok" | "error" | "untested"
}

// ConnectorParam describes one named input parameter for an EnterpriseConnectorEntry.
type ConnectorParam struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"` // "string" | "number" | "boolean"
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// EnterpriseConnectorEntry defines a zero-code HTTP business API connector
// (e.g. ERP order lookup, CRM customer profile, OA approval query) exposed to
// agents as a governed `biz__<id>` tool.
type EnterpriseConnectorEntry struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Description         string            `json:"description,omitempty"`
	Category            string            `json:"category,omitempty"` // "erp" | "crm" | "oa" | "kb" | "custom"
	Method              string            `json:"method"`             // "GET" | "POST" | "PUT" | "PATCH" | "DELETE"
	URL                 string            `json:"url"`                // supports {{param}} interpolation
	Headers             map[string]string `json:"headers,omitempty"`
	Params              []ConnectorParam  `json:"params,omitempty"`
	BodyTemplate        string            `json:"bodyTemplate,omitempty"`        // JSON body template with {{param}} placeholders
	AllowPrivateNetwork bool              `json:"allowPrivateNetwork,omitempty"` // opt-in for corporate intranet/LAN systems
	ReadOnly            bool              `json:"readOnly,omitempty"`
	TimeoutSec          int               `json:"timeoutSec,omitempty"` // default 15s
	Enabled             bool              `json:"enabled"`
	Status              string            `json:"status,omitempty"` // "ok" | "error" | "untested"
}

// AgentConfig is the on-disk config.json per agent. References global entries by ID.
type AgentConfig struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	ModelID     string           `json:"modelId"`
	Channels    []ChannelEntry   `json:"channels,omitempty"` // per-agent channel config (own bot tokens)
	ToolIDs     []string         `json:"toolIds,omitempty"`
	SkillIDs    []string         `json:"skillIds,omitempty"`
	AvatarColor string           `json:"avatarColor,omitempty"`
	Heartbeat   *HeartbeatConfig `json:"heartbeat,omitempty"` // nil = heartbeat disabled
	// ToolPolicy is stored as raw JSON and interpreted by the tools package to avoid import cycles.
	ToolPolicyRaw json.RawMessage `json:"toolPolicy,omitempty"`
}

type AuthConfig struct {
	Mode  string `json:"mode"`
	Token string `json:"token"`
}

// --- Legacy compat types (for migration) ---

type legacyConfig struct {
	Gateway  GatewayConfig   `json:"gateway"`
	Agents   AgentsConfig    `json:"agents"`
	Models   json.RawMessage `json:"models"`
	Channels json.RawMessage `json:"channels"`
	Auth     AuthConfig      `json:"auth"`
}

type legacyModelsConfig struct {
	Primary   string            `json:"primary"`
	APIKeys   map[string]string `json:"apiKeys"`
	Fallbacks []string          `json:"fallbacks"`
}

type legacyChannelsConfig struct {
	Telegram *legacyTelegramConfig `json:"telegram,omitempty"`
}

type legacyTelegramConfig struct {
	Enabled      bool    `json:"enabled"`
	BotToken     string  `json:"botToken"`
	DefaultAgent string  `json:"defaultAgent,omitempty"`
	AllowedFrom  []int64 `json:"allowedFrom,omitempty"`
}

// ── Config Migration System ────────────────────────────────────────────────────
//
// How to add a new migration:
//   1. Bump CurrentConfigVersion (e.g. 1 → 2)
//   2. Add a case in applyMigrations() for the new version
//   3. Write migration logic; set cfg.ConfigVersion = <new version> at the end
//
// Migrations run at startup (Load) after binary update, and are safe to run repeatedly.

func applyMigrations(cfg *Config, path string) {
	if cfg.ConfigVersion >= CurrentConfigVersion {
		return
	}
	migrated := false

	// ── v0 → v1 ──────────────────────────────────────────────────────────────
	// Changes: ensure every ModelEntry/ChannelEntry/ToolEntry/SkillEntry has a
	// non-empty ID; fill in missing default values introduced in v0.9.x.
	if cfg.ConfigVersion < 1 {
		log.Printf("[config] migrating v%d → v1", cfg.ConfigVersion)

		// Ensure all ModelEntry IDs are non-empty
		for i := range cfg.Models {
			if cfg.Models[i].ID == "" {
				cfg.Models[i].ID = randID()
				log.Printf("[config]   auto-assigned model ID: %s (%s)", cfg.Models[i].ID, cfg.Models[i].Name)
			}
			// Ensure Status has a value
			if cfg.Models[i].Status == "" {
				cfg.Models[i].Status = "untested"
			}
		}

		// Ensure all ChannelEntry IDs are non-empty
		for i := range cfg.Channels {
			if cfg.Channels[i].ID == "" {
				cfg.Channels[i].ID = randID()
				log.Printf("[config]   auto-assigned channel ID: %s (%s)", cfg.Channels[i].ID, cfg.Channels[i].Name)
			}
			if cfg.Channels[i].Status == "" {
				cfg.Channels[i].Status = "untested"
			}
		}

		// Ensure all ToolEntry IDs are non-empty
		for i := range cfg.Tools {
			if cfg.Tools[i].ID == "" {
				cfg.Tools[i].ID = randID()
				log.Printf("[config]   auto-assigned tool ID: %s (%s)", cfg.Tools[i].ID, cfg.Tools[i].Name)
			}
		}

		// Ensure gateway.bind default
		if cfg.Gateway.Bind == "" {
			cfg.Gateway.Bind = "lan"
		}

		// Ensure auth.mode default
		if cfg.Auth.Mode == "" {
			cfg.Auth.Mode = "token"
		}

		cfg.ConfigVersion = 1
		migrated = true
	}

	// ── v1 → v2 ──────────────────────────────────────────────────────────────
	// Changes (v0.9.18+):
	//   - Auto-set supportsTools=false for models matching noToolPatterns
	//   - Ensure at least one model has isDefault=true (auto-pick first if none)
	//   - Normalize baseUrl: strip trailing /v1 duplicate if present
	if cfg.ConfigVersion < 2 {
		log.Printf("[config] migrating v1 → v2")

		// 标记不支持工具调用的模型
		for i := range cfg.Models {
			if cfg.Models[i].SupportsTools == nil {
				supports := ModelSupportsTools(&cfg.Models[i])
				if !supports {
					f := false
					cfg.Models[i].SupportsTools = &f
					log.Printf("[config]   marked supportsTools=false: %s", cfg.Models[i].Name)
				}
			}
		}

		// 确保至少有一个默认模型
		hasDefault := false
		for _, m := range cfg.Models {
			if m.IsDefault {
				hasDefault = true
				break
			}
		}
		if !hasDefault && len(cfg.Models) > 0 {
			// 优先选第一个 Anthropic 模型，否则第一个
			chosen := 0
			for i, m := range cfg.Models {
				if m.Provider == "anthropic" {
					chosen = i
					break
				}
			}
			cfg.Models[chosen].IsDefault = true
			log.Printf("[config]   auto-set default model: %s", cfg.Models[chosen].Name)
		}

		cfg.ConfigVersion = 2
		migrated = true
	}

	// ── v2 → v3 ──────────────────────────────────────────────────────────────
	// Changes (v0.9.21+):
	//   - Extract apiKey from ModelEntry into shared ProviderEntry
	//   - Set model.ProviderID; clear model.APIKey (key now lives on provider)
	if cfg.ConfigVersion < 3 {
		log.Printf("[config] migrating v2 → v3: extracting provider API keys")

		// 为每个唯一的 (provider, apiKey, baseURL) 组合创建 ProviderEntry
		type provKey struct{ provider, apiKey, baseURL string }
		providerMap := map[provKey]string{} // provKey → provider ID

		// 先对现有 ProviderEntry 建索引（防止重复创建）
		for _, p := range cfg.Providers {
			k := provKey{p.Provider, p.APIKey, p.BaseURL}
			if _, exists := providerMap[k]; !exists {
				providerMap[k] = p.ID
			}
		}

		for i := range cfg.Models {
			m := &cfg.Models[i]
			if m.APIKey == "" || m.ProviderID != "" {
				continue // 无 apiKey 或已有 ProviderID，跳过
			}
			k := provKey{m.Provider, m.APIKey, m.BaseURL}
			pid, exists := providerMap[k]
			if !exists {
				// 新建 ProviderEntry
				pid = randID()
				providerName := providerDisplayName(m.Provider)
				cfg.Providers = append(cfg.Providers, ProviderEntry{
					ID:       pid,
					Name:     providerName,
					Provider: m.Provider,
					APIKey:   m.APIKey,
					BaseURL:  m.BaseURL,
					Status:   "untested",
				})
				providerMap[k] = pid
				log.Printf("[config]   created provider: %s (%s)", providerName, m.Provider)
			}
			m.ProviderID = pid
			m.APIKey = "" // key 已迁移到 ProviderEntry
			log.Printf("[config]   model %q linked to provider %s", m.Name, pid)
		}

		cfg.ConfigVersion = 3
		migrated = true
	}

	// ── future migrations go here ─────────────────────────────────────────────
	// if cfg.ConfigVersion < 3 { ... cfg.ConfigVersion = 3; migrated = true }

	if migrated {
		log.Printf("[config] migration complete → v%d, saving", cfg.ConfigVersion)
		if err := Save(path, cfg); err != nil {
			log.Printf("[config] warning: failed to save migrated config: %v", err)
		}
	}
}

// randID generates a short random hex ID (8 bytes = 16 hex chars).
func randID() string { return RandID() }

// RandID generates a random hex ID (exported for use by other packages).
func RandID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("secure random ID generation failed: %v", err))
	}
	return hex.EncodeToString(b)
}

func RandToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("secure random token generation failed: %v", err))
	}
	return hex.EncodeToString(b)
}

// Load reads aipanel.json from disk, auto-migrating legacy format.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Always read via legacyConfig first (uses json.RawMessage for models/channels
	// so it handles both old object-format and new array-format safely).
	var raw legacyConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	// Detect legacy format: if models is an object with "primary" field
	if raw.Models != nil {
		var lm legacyModelsConfig
		if json.Unmarshal(raw.Models, &lm) == nil && lm.Primary != "" {
			// Migrate legacy → new format and persist
			cfg := migrateFromLegacy(raw, lm)
			if err := cfg.Gateway.Validate(); err != nil {
				return nil, fmt.Errorf("invalid gateway config: %w", err)
			}
			_ = Save(path, &cfg)
			return &cfg, nil
		}
	}

	// New format: unmarshal directly into Config
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	// Apply any pending schema migrations and persist if changed
	applyMigrations(&cfg, path)

	// Resolve SecretRef values (e.g. {"$env": "ANTHROPIC_API_KEY"})
	if err := ResolveSecretRefs(&cfg); err != nil {
		return nil, fmt.Errorf("config secret resolution: %w", err)
	}
	if err := cfg.Gateway.Validate(); err != nil {
		return nil, fmt.Errorf("invalid gateway config: %w", err)
	}

	return &cfg, nil
}

func migrateFromLegacy(raw legacyConfig, lm legacyModelsConfig) Config {
	cfg := Config{
		Gateway:  raw.Gateway,
		Agents:   raw.Agents,
		Auth:     raw.Auth,
		Models:   []ModelEntry{},
		Channels: []ChannelEntry{},
		Tools:    []ToolEntry{},
		Skills:   []SkillEntry{},
	}

	// Migrate models
	for provider, key := range lm.APIKeys {
		model := ""
		name := ""
		id := ""
		switch provider {
		case "anthropic":
			model = "claude-sonnet-4-6"
			name = "Claude Sonnet 4"
			id = "anthropic-sonnet-4"
		case "openai":
			model = "gpt-4o"
			name = "GPT-4o"
			id = "openai-gpt4o"
		case "deepseek":
			model = "deepseek-chat"
			name = "DeepSeek V3"
			id = "deepseek-v3"
		default:
			id = provider
			name = provider
			model = provider
		}
		entry := ModelEntry{
			ID:        id,
			Name:      name,
			Provider:  provider,
			Model:     model,
			APIKey:    key,
			IsDefault: lm.Primary != "" && (provider+"/"+model == lm.Primary || (provider == "anthropic" && lm.Primary == "anthropic/claude-sonnet-4-6")),
			Status:    "untested",
		}
		cfg.Models = append(cfg.Models, entry)
	}

	// Migrate telegram channel
	if raw.Channels != nil {
		var lc legacyChannelsConfig
		if json.Unmarshal(raw.Channels, &lc) == nil && lc.Telegram != nil {
			t := lc.Telegram
			chConfig := map[string]string{
				"botToken": t.BotToken,
			}
			if t.DefaultAgent != "" {
				chConfig["defaultAgent"] = t.DefaultAgent
			}
			cfg.Channels = append(cfg.Channels, ChannelEntry{
				ID:      "telegram-main",
				Name:    "Telegram Bot",
				Type:    "telegram",
				Config:  chConfig,
				Enabled: t.Enabled,
				Status:  "untested",
			})
		}
	}

	return cfg
}

// Save writes config back to disk.
//
// File mode is 0600 (B014 fix, 26.5.10v7): the config holds Provider API
// keys and the auth bearer token, both of which leak credentials if any
// non-owner user on a shared host can read them. New saves are always
// 0600; we do NOT chmod existing files on upgrade (avoid modifying
// user-managed file metadata; see B014 spec for rationale).
func Save(path string, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	mutex := mutexForConfig(cfg)
	mutex.Lock()
	defer mutex.Unlock()
	return persist.WithFileLock(path, func() error {
		before := cfg
		if disk, err := loadResolvedDiskConfig(path); err == nil {
			before = disk
		}
		return saveUnlocked(path, before, cfg)
	})
}

// Transaction applies mutate to an isolated snapshot, durably replaces the
// config file, then publishes the new in-memory snapshot. A failed write never
// contaminates the live configuration.
func Transaction(path string, cfg *Config, mutate func(*Config) error) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	if mutate == nil {
		return fmt.Errorf("config mutation is nil")
	}
	mutex := mutexForConfig(cfg)
	mutex.Lock()
	defer mutex.Unlock()
	return persist.WithFileLock(path, func() error {
		before, err := Clone(cfg)
		if err != nil {
			return err
		}
		candidate, err := Clone(cfg)
		if err != nil {
			return err
		}
		if err := mutate(candidate); err != nil {
			return err
		}
		if err := saveUnlocked(path, before, candidate); err != nil {
			return err
		}
		*cfg = *candidate
		return nil
	})
}

// Snapshot returns a consistent deep copy for concurrent readers.
func Snapshot(cfg *Config) (*Config, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}
	mutex := mutexForConfig(cfg)
	mutex.RLock()
	defer mutex.RUnlock()
	return Clone(cfg)
}

// Clone returns a deep copy suitable for isolated mutation.
func Clone(cfg *Config) (*Config, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal config snapshot: %w", err)
	}
	var cloned Config
	if err := json.Unmarshal(data, &cloned); err != nil {
		return nil, fmt.Errorf("unmarshal config snapshot: %w", err)
	}
	return &cloned, nil
}

func saveUnlocked(path string, before, candidate *Config) error {
	if err := candidate.Gateway.Validate(); err != nil {
		return err
	}
	diskCandidate, err := Clone(candidate)
	if err != nil {
		return err
	}
	preserveSecretRefs(path, before, diskCandidate)
	data, err := json.MarshalIndent(diskCandidate, "", "  ")
	if err != nil {
		return err
	}
	return persist.AtomicWrite(path, data, 0600)
}

func loadResolvedDiskConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if err := ResolveSecretRefs(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Default returns sensible defaults for first run.
func Default() *Config {
	return &Config{
		Gateway:  GatewayConfig{Port: 8080, Bind: "lan"},
		Agents:   AgentsConfig{Dir: "./agents"},
		Models:   []ModelEntry{},
		Channels: []ChannelEntry{},
		Tools:    []ToolEntry{},
		Skills:   []SkillEntry{},
		Auth:     AuthConfig{Mode: "token", Token: RandToken()},
	}
}

// FindModel returns the model entry by ID.
func (c *Config) FindModel(id string) *ModelEntry {
	for i := range c.Models {
		if c.Models[i].ID == id {
			return &c.Models[i]
		}
	}
	return nil
}

// DefaultModel returns the first model marked as default, or the first model.
func (c *Config) DefaultModel() *ModelEntry {
	for i := range c.Models {
		if c.Models[i].IsDefault {
			return &c.Models[i]
		}
	}
	if len(c.Models) > 0 {
		return &c.Models[0]
	}
	return nil
}

// ModelProviderKey returns the provider and API key for the given model entry.
// This is used by the chat/runner system to construct the LLM client.
func (m *ModelEntry) ProviderModel() string {
	return m.Provider + "/" + m.Model
}

// FindProvider returns the ProviderEntry for the given ID.
func (c *Config) FindProvider(id string) *ProviderEntry {
	for i := range c.Providers {
		if c.Providers[i].ID == id {
			return &c.Providers[i]
		}
	}
	return nil
}

// providerDisplayName returns a human-friendly name for a provider type.
func providerDisplayName(provider string) string {
	names := map[string]string{
		"anthropic":  "Anthropic",
		"openai":     "OpenAI",
		"deepseek":   "DeepSeek",
		"openrouter": "OpenRouter",
		"zhipu":      "智谱 AI",
		"kimi":       "月之暗面 (Kimi)",
		"minimax":    "MiniMax",
		"qwen":       "阿里通义千问",
		"custom":     "自定义",
	}
	if n, ok := names[provider]; ok {
		return n
	}
	return provider
}
