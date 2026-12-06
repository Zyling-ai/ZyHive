// Package agent manages AI agent lifecycle and workspace files.
//
// Each agent has:
//   - config.json  — basic metadata (id, name, model)
//   - workspace/   — IDENTITY.md, SOUL.md, MEMORY.md, memory/
//   - sessions/    — sessions.json index + *.jsonl session files
package agent

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/memory"
	"github.com/Zyling-ai/zyhive/pkg/network"
	"github.com/Zyling-ai/zyhive/pkg/persist"
	"github.com/Zyling-ai/zyhive/pkg/safefs"
)

// SystemConfigAgentID is the reserved ID for the built-in configuration assistant.
// This agent cannot be deleted.
const SystemConfigAgentID = "__config__"

// Agent represents a single AI agent (employee) managed by the panel.
type Agent struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description,omitempty"`
	Model           string                  `json:"model"`                     // legacy: "provider/model"
	ModelID         string                  `json:"modelId"`                   // references Config.Models[].ID
	FallbackModelID string                  `json:"fallbackModelId,omitempty"` // optional backup model on primary outage/rate-limit
	Channels        []config.ChannelEntry   `json:"channels,omitempty"`        // per-agent channels (own bots)
	ToolIDs       []string                `json:"toolIds,omitempty"`
	SkillIDs      []string                `json:"skillIds,omitempty"`
	AvatarColor   string                  `json:"avatarColor,omitempty"`
	System        bool                    `json:"system,omitempty"` // built-in, cannot be deleted
	Env           map[string]string       `json:"env,omitempty"`    // per-agent environment variables for exec tool
	WorkspaceDir  string                  `json:"workspaceDir"`
	SessionDir    string                  `json:"sessionDir"`
	Status        string                  `json:"status"`               // "running" | "stopped" | "idle"
	Heartbeat     *config.HeartbeatConfig `json:"heartbeat,omitempty"`  // nil = heartbeat disabled
	ToolPolicyRaw json.RawMessage         `json:"toolPolicy,omitempty"` // nil = inherit global
}

// agentConfig is the on-disk config.json format for each agent.
type agentConfig struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description,omitempty"`
	Model           string                  `json:"model,omitempty"` // legacy compat
	ModelID         string                  `json:"modelId,omitempty"`
	FallbackModelID string                  `json:"fallbackModelId,omitempty"`
	Channels        []config.ChannelEntry   `json:"channels,omitempty"` // per-agent channels
	ToolIDs       []string                `json:"toolIds,omitempty"`
	SkillIDs      []string                `json:"skillIds,omitempty"`
	AvatarColor   string                  `json:"avatarColor,omitempty"`
	System        bool                    `json:"system,omitempty"`
	Env           map[string]string       `json:"env,omitempty"`        // per-agent env vars for exec
	Heartbeat     *config.HeartbeatConfig `json:"heartbeat,omitempty"`  // nil = disabled
	ToolPolicyRaw json.RawMessage         `json:"toolPolicy,omitempty"` // nil = inherit global
}

// Manager manages all agents under a root directory.
// Directory structure:
//
//	{rootDir}/{agentID}/
//	    config.json
//	    workspace/   (IDENTITY.md, SOUL.md, MEMORY.md, memory/)
//	    sessions/    (sessions.json + *.jsonl)
type Manager struct {
	rootDir string
	agents  map[string]*Agent
	mu      sync.RWMutex
}

// NewManager creates a new Manager rooted at the given directory.
func NewManager(rootDir string) *Manager {
	return &Manager{
		rootDir: rootDir,
		agents:  make(map[string]*Agent),
	}
}

// LoadAll scans rootDir for agent subdirectories and loads each agent's config.json.
// This should be called once at startup.
func (m *Manager) LoadAll() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := os.MkdirAll(m.rootDir, 0700); err != nil {
		return fmt.Errorf("create agents dir: %w", err)
	}
	if err := os.Chmod(m.rootDir, 0700); err != nil {
		return fmt.Errorf("secure agents dir: %w", err)
	}

	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return fmt.Errorf("read agents dir: %w", err)
	}

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := safefs.ValidateResourceID(e.Name()); err != nil {
			log.Printf("[manager] ignoring unsafe agent directory %q: %v", e.Name(), err)
			continue
		}
		agentDir, err := safefs.ConfineResource(m.rootDir, e.Name())
		if err != nil {
			log.Printf("[manager] ignoring unsafe agent directory %q: %v", e.Name(), err)
			continue
		}
		cfgPath := filepath.Join(agentDir, "config.json")

		data, err := os.ReadFile(cfgPath)
		if err != nil {
			// Skip directories without config.json
			continue
		}

		var cfg agentConfig
		if err := json.Unmarshal(data, &cfg); err != nil {
			continue
		}
		if cfg.ID != e.Name() || safefs.ValidateResourceID(cfg.ID) != nil {
			log.Printf("[manager] ignoring agent %q: config id %q does not match directory", e.Name(), cfg.ID)
			continue
		}
		if _, exists := m.agents[cfg.ID]; exists {
			log.Printf("[manager] ignoring duplicate agent id %q", cfg.ID)
			continue
		}
		if err := secureTree(agentDir); err != nil {
			return fmt.Errorf("secure agent %q: %w", cfg.ID, err)
		}

		wsDir := filepath.Join(agentDir, "workspace")
		m.agents[cfg.ID] = &Agent{
			ID:            cfg.ID,
			Name:          cfg.Name,
			Description:   cfg.Description,
			Model:           cfg.Model,
			ModelID:         cfg.ModelID,
			FallbackModelID: cfg.FallbackModelID,
			Channels:        cfg.Channels,
			ToolIDs:       cfg.ToolIDs,
			SkillIDs:      cfg.SkillIDs,
			AvatarColor:   cfg.AvatarColor,
			System:        cfg.System,
			Env:           cfg.Env,
			Heartbeat:     cfg.Heartbeat,
			WorkspaceDir:  wsDir,
			SessionDir:    filepath.Join(agentDir, "sessions"),
			Status:        "idle",
			ToolPolicyRaw: cfg.ToolPolicyRaw,
		}

		// Migrate flat MEMORY.md → hierarchical memory tree if needed
		if migrated, err := memory.MigrateFromFlatMemory(wsDir); err != nil {
			log.Printf("[manager] warning: memory migration failed for agent %s: %v", cfg.ID, err)
		} else if migrated {
			log.Printf("[manager] migrated agent %s from flat MEMORY.md to memory tree", cfg.ID)
		}

		// Migrate to network/ layout (move RELATIONS.md, rename user-profile→owner-profile).
		// Idempotent — safe on every startup.
		if err := network.MigrateIfNeeded(wsDir); err != nil {
			log.Printf("[manager] warning: network migration failed for agent %s: %v", cfg.ID, err)
		}
		// Ensure INDEX.md exists (covers brand-new agents that had nothing to migrate).
		if err := network.NewStore(wsDir).RefreshIndex(); err != nil {
			log.Printf("[manager] warning: refresh network INDEX failed for agent %s: %v", cfg.ID, err)
		}
	}

	return nil
}

// AgentsDir returns the root directory where all agent subdirectories live.
func (m *Manager) AgentsDir() string {
	return m.rootDir
}

// Get returns the agent with the given ID, or false if not found.
func (m *Manager) Get(id string) (*Agent, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.agents[id]
	return a, ok
}

// List returns all loaded agents.
func (m *Manager) List() []*Agent {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]*Agent, 0, len(m.agents))
	for _, a := range m.agents {
		result = append(result, a)
	}
	return result
}

// secureTree removes group/other permissions without following symlinks.
// Owner execute bits are preserved so existing workspace scripts remain usable.
func secureTree(root string) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			return os.Chmod(path, 0700)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		mode := os.FileMode(0600)
		if info.Mode().Perm()&0100 != 0 {
			mode = 0700
		}
		return os.Chmod(path, mode)
	})
}

// Create creates a new agent with the given id, name, and model.
// It creates the full directory structure:
//
//	{rootDir}/{id}/config.json
//	{rootDir}/{id}/workspace/  (with IDENTITY.md, SOUL.md, MEMORY.md, memory/)
//	{rootDir}/{id}/sessions/
//
// CreateOpts holds the options for creating a new agent.
type CreateOpts struct {
	ID            string                `json:"id"`
	Name          string                `json:"name"`
	Description   string                `json:"description,omitempty"`
	Model           string                `json:"model,omitempty"` // legacy: "provider/model"
	ModelID         string                `json:"modelId,omitempty"`
	FallbackModelID string                `json:"fallbackModelId,omitempty"`
	Channels        []config.ChannelEntry `json:"channels,omitempty"` // per-agent channels
	ToolIDs       []string              `json:"toolIds,omitempty"`
	SkillIDs      []string              `json:"skillIds,omitempty"`
	AvatarColor   string                `json:"avatarColor,omitempty"`
	System        bool                  `json:"system,omitempty"`
	Env           map[string]string     `json:"env,omitempty"`
	ToolPolicyRaw json.RawMessage       `json:"toolPolicy,omitempty"`
}

func (m *Manager) Create(id, name, model string) (*Agent, error) {
	return m.CreateWithOpts(CreateOpts{ID: id, Name: name, Model: model})
}

func (m *Manager) CreateWithOpts(opts CreateOpts) (*Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := safefs.ValidateResourceID(opts.ID); err != nil {
		return nil, fmt.Errorf("invalid agent id %q: %w", opts.ID, err)
	}
	if _, exists := m.agents[opts.ID]; exists {
		return nil, fmt.Errorf("agent %q already exists", opts.ID)
	}

	if err := os.MkdirAll(m.rootDir, 0700); err != nil {
		return nil, fmt.Errorf("create agents dir: %w", err)
	}
	if err := os.Chmod(m.rootDir, 0700); err != nil {
		return nil, fmt.Errorf("secure agents dir: %w", err)
	}
	agentDir, err := safefs.ConfineResource(m.rootDir, opts.ID)
	if err != nil {
		return nil, fmt.Errorf("resolve agent dir: %w", err)
	}
	if _, err := os.Lstat(agentDir); err == nil {
		return nil, fmt.Errorf("agent %q already exists on disk", opts.ID)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("inspect agent dir: %w", err)
	}
	workspaceDir := filepath.Join(agentDir, "workspace")
	sessionDir := filepath.Join(agentDir, "sessions")
	created := false
	defer func() {
		if created {
			_ = os.RemoveAll(agentDir)
		}
	}()

	// Create directory structure
	for _, dir := range []string{agentDir, workspaceDir, sessionDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, fmt.Errorf("create dir %s: %w", dir, err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			return nil, fmt.Errorf("secure dir %s: %w", dir, err)
		}
	}
	created = true

	// Write config.json
	cfg := agentConfig{
		ID:            opts.ID,
		Name:          opts.Name,
		Description:   opts.Description,
		Model:           opts.Model,
		ModelID:         opts.ModelID,
		FallbackModelID: opts.FallbackModelID,
		Channels:        opts.Channels,
		ToolIDs:       opts.ToolIDs,
		SkillIDs:      opts.SkillIDs,
		AvatarColor:   opts.AvatarColor,
		System:        opts.System,
		Env:           opts.Env,
		ToolPolicyRaw: opts.ToolPolicyRaw,
	}
	cfgData, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := persist.WriteFile(filepath.Join(agentDir, "config.json"), cfgData, 0600); err != nil {
		return nil, fmt.Errorf("write config.json: %w", err)
	}

	// Initialize workspace with identity files
	role := "AI Assistant"
	if err := InitWorkspace(workspaceDir, opts.Name, role); err != nil {
		return nil, fmt.Errorf("init workspace: %w", err)
	}
	if err := secureTree(agentDir); err != nil {
		return nil, fmt.Errorf("secure agent files: %w", err)
	}

	a := &Agent{
		ID:            opts.ID,
		Name:          opts.Name,
		Description:   opts.Description,
		Model:           opts.Model,
		ModelID:         opts.ModelID,
		FallbackModelID: opts.FallbackModelID,
		Channels:        opts.Channels,
		ToolIDs:       opts.ToolIDs,
		SkillIDs:      opts.SkillIDs,
		AvatarColor:   opts.AvatarColor,
		System:        opts.System,
		Env:           opts.Env,
		ToolPolicyRaw: opts.ToolPolicyRaw,
		WorkspaceDir:  workspaceDir,
		SessionDir:    sessionDir,
		Status:        "idle",
	}
	m.agents[opts.ID] = a
	created = false

	return a, nil
}

// Remove unloads an agent from memory and deletes its directory on disk.
// The caller is responsible for stopping any running bots before calling this.
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ag, ok := m.agents[id]
	if !ok {
		return fmt.Errorf("agent %q not found", id)
	}

	// System agents (e.g. config assistant) cannot be deleted
	if ag.System {
		return fmt.Errorf("agent %q is a system agent and cannot be deleted", id)
	}

	// Resolve from the trusted root and id instead of deleting a stored path.
	agentDir, err := safefs.ConfineResource(m.rootDir, id)
	if err != nil {
		return fmt.Errorf("resolve agent dir: %w", err)
	}
	if filepath.Clean(filepath.Dir(ag.WorkspaceDir)) != filepath.Clean(agentDir) {
		return fmt.Errorf("agent %q workspace is outside its managed directory", id)
	}
	if err := os.RemoveAll(agentDir); err != nil {
		return fmt.Errorf("remove agent dir: %w", err)
	}

	delete(m.agents, id)
	return nil
}

// UpdateOpts holds fields that can be patched on an existing agent.
// Pointer fields: nil means "leave unchanged"; non-nil means "apply this value".
// Slice fields: nil means "leave unchanged"; non-nil (even empty) means "replace".
type UpdateOpts struct {
	Name          *string                 `json:"name,omitempty"`
	Description   *string                 `json:"description,omitempty"`
	ModelID         *string                 `json:"modelId,omitempty"`
	FallbackModelID *string                 `json:"fallbackModelId,omitempty"`
	Model           *string                 `json:"model,omitempty"`
	AvatarColor   *string                 `json:"avatarColor,omitempty"`
	ToolIDs       []string                `json:"toolIds"`
	SkillIDs      []string                `json:"skillIds"`
	Env           map[string]string       `json:"env"` // nil = leave unchanged; non-nil (even empty) = replace
	HeartbeatSet  bool                    // true = apply Heartbeat (even if nil = clear)
	Heartbeat     *config.HeartbeatConfig // nil = disable heartbeat
	ToolPolicySet bool                    // true = apply ToolPolicyRaw (even if nil/empty = clear policy)
	ToolPolicyRaw json.RawMessage         // raw JSON for toolPolicy; nil = no policy
}

// UpdateAgent patches an agent's config fields and persists to disk.
func (m *Manager) UpdateAgent(agentID string, opts UpdateOpts) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ag, ok := m.agents[agentID]
	if !ok {
		return fmt.Errorf("agent %q not found", agentID)
	}

	agentDir := filepath.Join(m.rootDir, agentID)
	cfgPath := filepath.Join(agentDir, "config.json")

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("read config.json: %w", err)
	}
	var cfg agentConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse config.json: %w", err)
	}

	candidate := *ag
	if opts.Name != nil {
		cfg.Name = *opts.Name
		candidate.Name = *opts.Name
	}
	if opts.Description != nil {
		cfg.Description = *opts.Description
		candidate.Description = *opts.Description
	}
	if opts.ModelID != nil {
		cfg.ModelID = *opts.ModelID
		candidate.ModelID = *opts.ModelID
	}
	if opts.FallbackModelID != nil {
		cfg.FallbackModelID = *opts.FallbackModelID
		candidate.FallbackModelID = *opts.FallbackModelID
	}
	if opts.Model != nil {
		cfg.Model = *opts.Model
		candidate.Model = *opts.Model
	}
	if opts.AvatarColor != nil {
		cfg.AvatarColor = *opts.AvatarColor
		candidate.AvatarColor = *opts.AvatarColor
	}
	if opts.ToolIDs != nil {
		cfg.ToolIDs = opts.ToolIDs
		candidate.ToolIDs = append([]string(nil), opts.ToolIDs...)
	}
	if opts.SkillIDs != nil {
		cfg.SkillIDs = opts.SkillIDs
		candidate.SkillIDs = append([]string(nil), opts.SkillIDs...)
	}
	if opts.Env != nil {
		cfg.Env = opts.Env
		candidate.Env = cloneStringMap(opts.Env)
	}
	if opts.HeartbeatSet {
		cfg.Heartbeat = opts.Heartbeat
		candidate.Heartbeat = opts.Heartbeat
	}
	if opts.ToolPolicySet {
		cfg.ToolPolicyRaw = opts.ToolPolicyRaw
		candidate.ToolPolicyRaw = append(json.RawMessage(nil), opts.ToolPolicyRaw...)
	}

	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config.json: %w", err)
	}
	if err := persist.WriteFile(cfgPath, out, 0600); err != nil {
		return err
	}
	*ag = candidate
	return nil
}

// SetAgentEnvVar sets or deletes a single environment variable for an agent.
// If value is "" and delete is true, the key is removed; otherwise it is upserted.
// Persists to disk immediately (same as UpdateAgent with Env set).
func (m *Manager) SetAgentEnvVar(agentID, key, value string, remove bool) error {
	m.mu.Lock()
	ag, ok := m.agents[agentID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("agent %q not found", agentID)
	}
	// Build merged env map
	merged := make(map[string]string, len(ag.Env)+1)
	for k, v := range ag.Env {
		merged[k] = v
	}
	if remove {
		delete(merged, key)
	} else {
		merged[key] = value
	}
	m.mu.Unlock()
	return m.UpdateAgent(agentID, UpdateOpts{Env: merged})
}

// UpdateChannels replaces the channel config for an agent and persists it to disk.
func (m *Manager) UpdateChannels(agentID string, channels []config.ChannelEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ag, ok := m.agents[agentID]
	if !ok {
		return fmt.Errorf("agent %q not found", agentID)
	}

	// Read existing config.json, update channels, write back
	agentDir := filepath.Join(m.rootDir, agentID)
	cfgPath := filepath.Join(agentDir, "config.json")

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("read config.json: %w", err)
	}
	var cfg agentConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse config.json: %w", err)
	}
	clonedChannels := cloneChannels(channels)
	cfg.Channels = clonedChannels
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := persist.WriteFile(cfgPath, out, 0600); err != nil {
		return err
	}
	ag.Channels = clonedChannels
	return nil
}

// UpdateChannelStatus sets the status (and optionally botName) for a specific channel.
// Called by the BotPool callback when a Telegram bot connects successfully.
func (m *Manager) UpdateChannelStatus(agentID, channelID, status, botName string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ag, ok := m.agents[agentID]
	if !ok {
		return
	}
	channels := cloneChannels(ag.Channels)
	changed := false
	for i := range channels {
		if channels[i].ID == channelID {
			channels[i].Status = status
			if botName != "" {
				if channels[i].Config == nil {
					channels[i].Config = map[string]string{}
				}
				channels[i].Config["botName"] = botName
			}
			changed = true
			break
		}
	}
	if !changed {
		return
	}

	// Persist to disk
	cfgPath := filepath.Join(m.rootDir, agentID, "config.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return
	}
	var cfg agentConfig
	if json.Unmarshal(data, &cfg) != nil {
		return
	}
	cfg.Channels = channels
	out, _ := json.MarshalIndent(cfg, "", "  ")
	if err := persist.WriteFile(cfgPath, out, 0600); err != nil {
		log.Printf("[manager] failed to persist channel status for agent %s: %v", agentID, err)
		return
	}
	ag.Channels = channels
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneChannels(source []config.ChannelEntry) []config.ChannelEntry {
	if source == nil {
		return nil
	}
	cloned := make([]config.ChannelEntry, len(source))
	for i, entry := range source {
		cloned[i] = entry
		cloned[i].Config = cloneStringMap(entry.Config)
	}
	return cloned
}

// FindAgentByBotToken returns the agent and channel that use the given bot token,
// excluding excludeAgentID (so an agent can update its own token without false conflict).
// Returns nil if no other agent uses this token.
func (m *Manager) FindAgentByBotToken(token, excludeAgentID string) (*Agent, string) {
	if token == "" {
		return nil, ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, ag := range m.agents {
		if ag.ID == excludeAgentID {
			continue
		}
		for _, ch := range ag.Channels {
			if ch.Type == "telegram" && ch.Config["botToken"] == token {
				return ag, ch.Name
			}
		}
	}
	return nil, ""
}

// GetAllowFrom returns the live allowedFrom list for a specific channel of an agent.
// This is called on every Telegram message by the bot, so admin approvals in the Web UI
// take effect immediately without restarting the bot process.
func (m *Manager) GetAllowFrom(agentID, channelID string) []int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()

	ag, ok := m.agents[agentID]
	if !ok {
		return nil
	}
	for _, ch := range ag.Channels {
		if ch.ID == channelID {
			raw := ch.Config["allowedFrom"]
			if raw == "" {
				return nil
			}
			var ids []int64
			for _, s := range splitTrim(raw) {
				if id, err := parseInt64(s); err == nil {
					ids = append(ids, id)
				}
			}
			return ids
		}
	}
	return nil
}

// GetAllowFromStr returns the live allowedFrom list as strings for a specific channel.
// Used by Feishu channels where IDs are open_id strings, not int64.
func (m *Manager) GetAllowFromStr(agentID, channelID string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ag, ok := m.agents[agentID]
	if !ok {
		return nil
	}
	for _, ch := range ag.Channels {
		if ch.ID == channelID {
			raw := ch.Config["allowedFrom"]
			if raw == "" {
				return nil
			}
			return splitTrim(raw)
		}
	}
	return nil
}

// EnsureSystemConfigAgent creates or updates the built-in configuration assistant.
// It always syncs to the current default model so the config agent stays up to date.
func (m *Manager) EnsureSystemConfigAgent(cfg *config.Config) error {
	// Resolve model: prefer default, fall back to first
	modelID := ""
	model := ""
	if dm := cfg.DefaultModel(); dm != nil {
		modelID = dm.ID
		model = dm.ProviderModel()
	} else if len(cfg.Models) > 0 {
		modelID = cfg.Models[0].ID
		model = cfg.Models[0].ProviderModel()
	}

	// If already exists, sync model to current default and return
	if existing, exists := m.Get(SystemConfigAgentID); exists {
		if existing.ModelID != modelID || existing.Model != model {
			_ = m.UpdateAgent(SystemConfigAgentID, UpdateOpts{
				Model:   &model,
				ModelID: &modelID,
			})
			log.Printf("[manager] synced system config agent model → %s", model)
		}
		return nil
	}

	a, err := m.CreateWithOpts(CreateOpts{
		ID:          SystemConfigAgentID,
		Name:        "配置助手",
		Description: "系统内置 AI 配置助手，帮助创建和配置其他 AI 成员",
		Model:       model,
		ModelID:     modelID,
		AvatarColor: "#6366f1",
		System:      true,
	})
	if err != nil {
		return fmt.Errorf("create system config agent: %w", err)
	}

	// Write SOUL.md for the config assistant
	soul := `# SOUL.md - 配置助手

我是 ZyHive 内置的配置助手，专门帮助用户设计和创建 AI 成员。

## 核心职责
- 根据用户描述，生成 AI 成员的 IDENTITY.md 和 SOUL.md
- 提供专业的角色设计建议
- 用 JSON 格式输出可一键应用的配置

## 行为准则
- 直接给出建议，不废话
- 生成的配置要实用、清晰
- 如果用户描述不清晰，先问清楚再生成
`
	soulPath := filepath.Join(a.WorkspaceDir, "SOUL.md")
	if err := os.WriteFile(soulPath, []byte(soul), 0644); err != nil {
		log.Printf("[manager] warning: write config agent SOUL.md: %v", err)
	}

	log.Printf("[manager] created system config agent: %s", SystemConfigAgentID)
	return nil
}

func splitTrim(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseInt64(s string) (int64, error) {
	var v int64
	_, err := fmt.Sscanf(s, "%d", &v)
	return v, err
}
