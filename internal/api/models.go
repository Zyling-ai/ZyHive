// Model registry CRUD handlers.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/gin-gonic/gin"
)

type modelHandler struct {
	cfg        *config.Config
	configPath string
}

// ModelWithProviderStatus 附加 provider 健康状态与模型能力矩阵, 供前端过滤/提示
type ModelWithProviderStatus struct {
	config.ModelEntry
	ProviderStatus string                 `json:"providerStatus,omitempty"` // "ok" | "error" | "untested"
	Capabilities   *llm.ModelCapabilities `json:"capabilities,omitempty"`
}

// List GET /api/models
func (h *modelHandler) List(c *gin.Context) {
	snapshot, err := config.Snapshot(h.cfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	models := snapshot.Models
	if models == nil {
		models = []config.ModelEntry{}
	}
	// 构造 provider 状态 map
	provStatus := make(map[string]string, len(snapshot.Providers))
	for _, p := range snapshot.Providers {
		provStatus[p.ID] = p.Status
	}
	// Mask keys in response + 注入 supportsTools 计算结果 + 附加 providerStatus
	result := make([]ModelWithProviderStatus, len(models))
	for i := range models {
		m := models[i]
		m.APIKey = maskKey(m.APIKey)
		if m.SupportsTools == nil {
			v := config.ModelSupportsTools(&m)
			m.SupportsTools = &v
		}
		ps := provStatus[m.ProviderID]
		if ps == "" {
			ps = "untested"
		}
		caps := llm.LookupModel(m.ProviderModel())
		result[i] = ModelWithProviderStatus{ModelEntry: m, ProviderStatus: ps, Capabilities: &caps}
	}
	c.JSON(http.StatusOK, result)
}

// Create POST /api/models
func (h *modelHandler) Create(c *gin.Context) {
	var entry config.ModelEntry
	if err := c.ShouldBindJSON(&entry); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	entry.ID = strings.TrimSpace(entry.ID)
	entry.Name = strings.TrimSpace(entry.Name)
	entry.Provider = strings.TrimSpace(entry.Provider)
	entry.Model = strings.TrimSpace(entry.Model)
	snapshot, err := config.Snapshot(h.cfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := validateModelEntry(&entry, snapshot); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	entry.BaseURL = strings.TrimRight(strings.TrimSpace(entry.BaseURL), "/")
	_, effectiveBaseURL := config.ResolveCredentials(&entry, snapshot.Providers)
	if err := llm.ValidateProviderBaseURL(c.Request.Context(), entry.Provider, effectiveBaseURL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "baseUrl is blocked: " + err.Error()})
		return
	}
	if entry.Status == "" {
		entry.Status = "untested"
	}
	err = config.Transaction(h.path(), h.cfg, func(candidate *config.Config) error {
		if err := validateModelEntry(&entry, candidate); err != nil {
			return err
		}
		for _, model := range candidate.Models {
			if model.ID == entry.ID {
				return errModelExists
			}
		}
		candidate.Models = append(candidate.Models, entry)
		return nil
	})
	if errors.Is(err, errModelExists) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save config: " + err.Error()})
		return
	}
	entry.APIKey = maskKey(entry.APIKey)
	c.JSON(http.StatusCreated, entry)
}

func validateModelEntry(entry *config.ModelEntry, cfg *config.Config) error {
	switch {
	case entry.ID == "":
		return fmt.Errorf("id is required")
	case entry.Name == "":
		return fmt.Errorf("name is required")
	case entry.Provider == "":
		return fmt.Errorf("provider is required")
	case entry.Model == "":
		return fmt.Errorf("model is required")
	}
	if entry.ProviderID == "" {
		return nil
	}
	provider := cfg.FindProvider(entry.ProviderID)
	if provider == nil {
		return fmt.Errorf("providerId %q does not exist", entry.ProviderID)
	}
	if provider.Provider != entry.Provider {
		return fmt.Errorf("providerId %q has type %q, not %q", entry.ProviderID, provider.Provider, entry.Provider)
	}
	return nil
}

// Update PATCH /api/models/:id
func (h *modelHandler) Update(c *gin.Context) {
	id := c.Param("id")
	var patch config.ModelEntry
	if err := c.ShouldBindJSON(&patch); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var result config.ModelEntry
	err := config.Transaction(h.path(), h.cfg, func(candidate *config.Config) error {
		for i := range candidate.Models {
			if candidate.Models[i].ID == id {
				m := &candidate.Models[i]
				effectiveProvider := m.Provider
				if patch.Provider != "" {
					effectiveProvider = patch.Provider
				}
				validatedBaseURL := m.BaseURL
				if patch.BaseURL != "" {
					validatedBaseURL = strings.TrimRight(strings.TrimSpace(patch.BaseURL), "/")
				}
				if patch.Provider != "" || patch.BaseURL != "" {
					if err := llm.ValidateProviderBaseURL(c.Request.Context(), effectiveProvider, validatedBaseURL); err != nil {
						return fmt.Errorf("baseUrl is blocked: %w", err)
					}
				}
				if patch.Name != "" {
					m.Name = patch.Name
				}
				if patch.Provider != "" {
					m.Provider = patch.Provider
				}
				if patch.Model != "" {
					m.Model = patch.Model
				}
				if patch.APIKey != "" && !ismasked(patch.APIKey) {
					m.APIKey = patch.APIKey
				}
				if patch.BaseURL != "" {
					m.BaseURL = validatedBaseURL
				}
				m.IsDefault = patch.IsDefault
				if patch.Status != "" {
					m.Status = patch.Status
				}
				if err := validateModelEntry(m, candidate); err != nil {
					return err
				}
				result = *m
				return nil
			}
		}
		return errModelNotFound
	})
	if errors.Is(err, errModelNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "model not found"})
		return
	}
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "baseUrl is blocked") || strings.Contains(err.Error(), "providerId") {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	result.APIKey = maskKey(result.APIKey)
	c.JSON(http.StatusOK, result)
}

// Delete DELETE /api/models/:id
func (h *modelHandler) Delete(c *gin.Context) {
	id := c.Param("id")
	err := config.Transaction(h.path(), h.cfg, func(candidate *config.Config) error {
		for i := range candidate.Models {
			if candidate.Models[i].ID == id {
				candidate.Models = append(candidate.Models[:i], candidate.Models[i+1:]...)
				return nil
			}
		}
		return errModelNotFound
	})
	if errors.Is(err, errModelNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "model not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save config: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// resolveKey returns the effective API key for a model:
// uses the stored key if non-empty, otherwise falls back to the env var for that provider.
func resolveKey(m *config.ModelEntry) string {
	return resolveKeyWithProviders(m, nil)
}

func resolveKeyWithProviders(m *config.ModelEntry, providers []config.ProviderEntry) string {
	// 优先从关联 ProviderEntry 取 key
	if m.ProviderID != "" && len(providers) > 0 {
		apiKey, _ := config.ResolveCredentials(m, providers)
		if apiKey != "" && !ismasked(apiKey) {
			return apiKey
		}
	}
	// 向后兼容：model 自带 apiKey
	if m.APIKey != "" && !ismasked(m.APIKey) {
		return m.APIKey
	}
	// 兜底：环境变量
	if envVar, ok := envVarForProvider[m.Provider]; ok {
		return os.Getenv(envVar)
	}
	return ""
}

// Test POST /api/models/:id/test
func (h *modelHandler) Test(c *gin.Context) {
	id := c.Param("id")
	snapshot, err := config.Snapshot(h.cfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	m := snapshot.FindModel(id)
	if m == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "model not found"})
		return
	}
	key := resolveKeyWithProviders(m, snapshot.Providers)
	if key == "" && llm.RequiresAPIKey(m.Provider) {
		c.JSON(http.StatusBadRequest, gin.H{
			"valid": false,
			"error": fmt.Sprintf("未配置 API Key（也未找到 %s 环境变量）", envVarForProvider[m.Provider]),
		})
		return
	}
	_, resolvedBase := config.ResolveCredentials(m, snapshot.Providers)
	var valid bool
	var errMsg string
	switch m.Provider {
	case "anthropic":
		valid, errMsg = testAnthropicKey(key, resolvedBase)
	case "gemini", "google":
		valid, errMsg = testGeminiKey(key, resolvedBase)
	case "openai", "openai-responses":
		if resolvedBase == "" {
			valid, errMsg = testOpenAIKey(key)
		} else {
			valid, errMsg = testOpenAICompatKey(m.Provider, key, resolvedBase)
		}
	case "deepseek", "moonshot", "kimi", "zhipu", "glm", "minimax", "qwen", "dashscope", "doubao", "ark", "volcengine", "siliconflow", "openrouter", "custom", "ollama":
		baseURL := resolvedBase
		if baseURL == "" {
			baseURL = defaultBaseURLForProvider(m.Provider)
		}
		valid, errMsg = testOpenAICompatKey(m.Provider, key, baseURL)
	default:
		// 通用 OpenAI-compatible 尝试
		valid, errMsg = testOpenAICompatKey(m.Provider, key, resolvedBase)
	}
	status := "error"
	if valid {
		status = "ok"
	}
	if err := config.Transaction(h.path(), h.cfg, func(candidate *config.Config) error {
		model := candidate.FindModel(id)
		if model == nil {
			return errModelNotFound
		}
		model.Status = status
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save config: " + err.Error()})
		return
	}
	result := gin.H{"valid": valid}
	if errMsg != "" {
		result["error"] = errMsg
	}
	c.JSON(http.StatusOK, result)
}

// EnvKeys GET /api/models/env-keys
// Returns API keys found in environment variables, masked for display.
func (h *modelHandler) EnvKeys(c *gin.Context) {
	type EnvKey struct {
		Provider string `json:"provider"`
		EnvVar   string `json:"envVar"`
		Masked   string `json:"masked"`
		BaseURL  string `json:"baseUrl,omitempty"`
	}

	checks := []struct {
		provider string
		envVar   string
		baseURL  string
	}{
		{"anthropic", "ANTHROPIC_API_KEY", "https://api.anthropic.com"},
		{"openai", "OPENAI_API_KEY", "https://api.openai.com"},
		{"gemini", "GEMINI_API_KEY", "https://generativelanguage.googleapis.com/v1beta"},
		{"deepseek", "DEEPSEEK_API_KEY", "https://api.deepseek.com"},
		{"openrouter", "OPENROUTER_API_KEY", "https://openrouter.ai/api"},
	}

	found := []EnvKey{}
	for _, ch := range checks {
		val := os.Getenv(ch.envVar)
		if val != "" {
			found = append(found, EnvKey{
				Provider: ch.provider,
				EnvVar:   ch.envVar,
				Masked:   maskKey(val),
				BaseURL:  ch.baseURL,
			})
		}
	}
	c.JSON(http.StatusOK, gin.H{"envKeys": found})
}

// envVarForProvider returns the env var name for a given provider.
var envVarForProvider = map[string]string{
	"anthropic":        "ANTHROPIC_API_KEY",
	"openai":           "OPENAI_API_KEY",
	"openai-responses": "OPENAI_API_KEY",
	"gemini":           "GEMINI_API_KEY",
	"google":           "GEMINI_API_KEY",
	"deepseek":         "DEEPSEEK_API_KEY",
	"qwen":             "DASHSCOPE_API_KEY",
	"doubao":           "ARK_API_KEY",
	"siliconflow":      "SILICONFLOW_API_KEY",
	"openrouter":       "OPENROUTER_API_KEY",
}

// providerHardcodedModels 为不支持 /v1/models 端点的 provider 提供 2026 兜底模型列表。
// 当 API 返回 404/405/501 时自动回退到此列表。
var providerHardcodedModels = map[string][]string{
	"gemini": {
		"gemini-2.5-pro",
		"gemini-2.5-flash",
		"gemini-2.5-flash-lite",
		"gemini-3-pro-preview",
		"gemini-3-flash-preview",
	},
	"minimax": {
		"MiniMax-M2",
		"MiniMax-M1",
		"MiniMax-Text-01",
	},
	"zhipu": {
		"glm-4.6",
		"glm-4.5",
		"glm-4.5-air",
		"glm-4.5-flash",
	},
	"kimi": {
		"kimi-k2-0905-preview",
		"kimi-k2-thinking",
		"moonshot-v1-128k",
	},
	"qwen": {
		"qwen3-max",
		"qwen3-plus",
		"qwen3-coder-plus",
		"qwen-max",
		"qwen-plus",
	},
	"doubao": {
		"doubao-seed-1-6-250615",
		"doubao-1-5-pro-32k-250115",
		"doubao-1-5-thinking-pro-250415",
		"deepseek-r1-250120",
	},
	"siliconflow": {
		"deepseek-ai/DeepSeek-V3",
		"deepseek-ai/DeepSeek-R1",
		"Qwen/Qwen2.5-72B-Instruct",
		"Qwen/QwQ-32B",
	},
}

// FetchModels GET /api/models/probe?baseUrl=...&apiKey=...&provider=...&providerId=...
// Proxies to {baseUrl}/v1/models and returns a unified model list.
// If providerId is set, looks up apiKey and baseUrl from cfg.Providers.
// If apiKey is empty, falls back to environment variable for the given provider.
// OpenRouter public endpoint works without any apiKey.
func (h *modelHandler) FetchModels(c *gin.Context) {
	baseURL := strings.TrimRight(c.Query("baseUrl"), "/")
	apiKey := c.Query("apiKey")
	provider := c.Query("provider")
	providerID := c.Query("providerId")

	// 优先从 ProviderEntry 取 key 和 baseURL
	if providerID != "" {
		snapshot, err := config.Snapshot(h.cfg)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if p := snapshot.FindProvider(providerID); p != nil {
			if apiKey == "" {
				apiKey = p.APIKey
			}
			if baseURL == "" && p.BaseURL != "" {
				baseURL = strings.TrimRight(p.BaseURL, "/")
			}
			if provider == "" {
				provider = p.Provider
			}
		}
	}

	// Fallback to env var if no key provided
	if apiKey == "" && provider != "" {
		if envVar, ok := envVarForProvider[provider]; ok {
			apiKey = os.Getenv(envVar)
		}
	}

	if baseURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "baseUrl is required"})
		return
	}

	// baseURL may already include /v1 or /v1beta
	var target string
	if provider == "gemini" || provider == "google" {
		if strings.HasSuffix(baseURL, "/v1beta") || strings.HasSuffix(baseURL, "/v1") {
			target = baseURL + "/models?pageSize=100"
		} else {
			target = baseURL + "/v1beta/models?pageSize=100"
		}
	} else if strings.HasSuffix(baseURL, "/v1") {
		target = baseURL + "/models"
	} else {
		target = baseURL + "/v1/models"
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), "GET", target, nil)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid url: " + err.Error()})
		return
	}

	// Provider-specific headers
	switch provider {
	case "anthropic":
		// Anthropic uses x-api-key + version header; Bearer is optional but also supported
		if apiKey != "" {
			req.Header.Set("x-api-key", apiKey)
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		req.Header.Set("anthropic-version", "2023-06-01")
	case "gemini", "google":
		if apiKey != "" {
			req.Header.Set("x-goog-api-key", apiKey)
		}
	default:
		// OpenAI-compatible: standard Bearer token only
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
	}
	req.Header.Set("User-Agent", "ai-panel/0.4.0")

	// If still no key and not OpenRouter (which has a public endpoint), warn early
	if apiKey == "" && provider != "openrouter" && provider != "" && llm.RequiresAPIKey(provider) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("未配置 API Key（也未找到 %s 环境变量），请填写后再获取", envVarForProvider[provider]),
		})
		return
	}

	client, clientErr := llm.NewProviderHTTPClient(provider, baseURL, 20*time.Second)
	if clientErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request blocked: " + clientErr.Error()})
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "request failed: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != 200 {
		// 尝试硬编码兜底（适合 MiniMax/Kimi 等不支持 /v1/models 的 provider）
		if hardcoded, ok := providerHardcodedModels[provider]; ok {
			type ModelInfo struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			models := make([]ModelInfo, 0, len(hardcoded))
			for _, id := range hardcoded {
				models = append(models, ModelInfo{ID: id, Name: id})
			}
			c.JSON(http.StatusOK, gin.H{"models": models, "source": "builtin"})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{
			"error": fmt.Sprintf("provider returned %d: %s", resp.StatusCode, truncate(string(body), 300)),
		})
		return
	}

	// Parse standard OpenAI-compatible response: {"data": [{id, name/display_name, ...}]}
	var raw struct {
		Data []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
			Object      string `json:"object"`
		} `json:"data"`
		// Some providers return a flat array instead
	}

	type ModelInfo struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	// Native Gemini /v1beta/models returns {"models": [{"name": "models/gemini-...", "displayName": "...", "supportedGenerationMethods": [...]}]}
	if provider == "gemini" || provider == "google" {
		var gemRaw struct {
			Models []struct {
				Name                       string   `json:"name"`
				DisplayName                string   `json:"displayName"`
				SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &gemRaw); err == nil && len(gemRaw.Models) > 0 {
			models := make([]ModelInfo, 0, len(gemRaw.Models))
			for _, m := range gemRaw.Models {
				supportsGen := false
				for _, method := range m.SupportedGenerationMethods {
					if method == "generateContent" || method == "streamGenerateContent" {
						supportsGen = true
						break
					}
				}
				if !supportsGen {
					continue
				}
				id := strings.TrimPrefix(m.Name, "models/")
				name := m.DisplayName
				if name == "" {
					name = id
				}
				models = append(models, ModelInfo{ID: id, Name: name})
			}
			c.JSON(http.StatusOK, gin.H{"models": models, "count": len(models)})
			return
		}
	}

	if err := json.Unmarshal(body, &raw); err != nil || len(raw.Data) == 0 {
		// Fallback: maybe it's a flat array of strings or objects
		var flat []json.RawMessage
		if json.Unmarshal(body, &flat) == nil && len(flat) > 0 {
			models := make([]ModelInfo, 0, len(flat))
			for _, item := range flat {
				var obj struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}
				if json.Unmarshal(item, &obj) == nil && obj.ID != "" {
					if obj.Name == "" {
						obj.Name = obj.ID
					}
					models = append(models, ModelInfo{ID: obj.ID, Name: obj.Name})
				}
			}
			c.JSON(http.StatusOK, gin.H{"models": models, "count": len(models)})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": "unexpected response format"})
		return
	}

	models := make([]ModelInfo, 0, len(raw.Data))
	for _, d := range raw.Data {
		// Skip non-chat models (embeddings, TTS, image, completions-only, etc.)
		if !isChatCompatible(provider, d.ID) {
			continue
		}
		name := d.Name
		if name == "" {
			name = d.DisplayName
		}
		if name == "" {
			name = d.ID
		}
		models = append(models, ModelInfo{ID: d.ID, Name: name})
	}

	c.JSON(http.StatusOK, gin.H{"models": models, "count": len(models)})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func (h *modelHandler) path() string {
	path := h.configPath
	if path == "" {
		path = "aipanel.json"
	}
	return path
}

var (
	errModelExists   = errors.New("model id already exists")
	errModelNotFound = errors.New("model not found")
)

func ismasked(s string) bool {
	return len(s) > 3 && s[len(s)-3:] == "***"
}

// isChatCompatible returns true if the model supports /v1/chat/completions.
// For providers that only expose chat models (deepseek, anthropic, etc.) we allow all.
// For OpenAI and OpenAI-compatible providers we filter out known non-chat model prefixes.
func isChatCompatible(provider, modelID string) bool {
	// Non-OpenAI providers typically only list chat models — allow all.
	switch provider {
	case "anthropic", "deepseek", "minimax", "zhipu", "moonshot",
		"openrouter", "ollama", "qwen", "kimi", "baidu", "yi":
		return true
	}

	// For OpenAI (and generic openai-compatible), filter out known non-chat prefixes/suffixes.
	id := strings.ToLower(modelID)

	// Explicitly blocked prefixes (non-chat models)
	blocked := []string{
		"text-embedding-",  // embeddings
		"text-search-",     // search embeddings
		"text-similarity-", // similarity embeddings
		"text-moderation-", // moderation
		"text-davinci-00",  // old completions (text-davinci-001/002/003)
		"davinci-00",       // davinci-002
		"babbage-00",       // babbage-002
		"code-davinci-",    // codex
		"code-cushman-",
		"tts-",             // text-to-speech
		"whisper-",         // speech-to-text
		"dall-e-",          // image generation
		"omni-moderation-", // moderation
		"text-ada-",
		"text-babbage-",
		"text-curie-",
		"text-davinci-edit-",
		"davinci:", // fine-tune base
		"curie:",
		"babbage:",
		"ada:",
	}
	for _, prefix := range blocked {
		if strings.HasPrefix(id, prefix) {
			return true == false // false — blocked
		}
	}

	// Blocked exact IDs
	switch id {
	case "davinci", "curie", "babbage", "ada",
		"davinci-002", "babbage-002":
		return false
	}

	return true
}
