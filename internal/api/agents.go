// Agent CRUD handlers.
package api

import (
	"encoding/json"
	"net/http"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/cron"
	"github.com/Zyling-ai/zyhive/pkg/tools"
	"github.com/gin-gonic/gin"
)

type agentHandler struct {
	cfg        *config.Config
	manager    *agent.Manager
	pool       *agent.Pool
	botCtrl    BotControl
	cronEngine *cron.Engine // optional: used to clean up jobs on agent deletion
}

// AgentInfo is the JSON shape returned to the frontend.
type AgentInfo struct {
	ID              string                  `json:"id"`
	Name            string                  `json:"name"`
	Description     string                  `json:"description,omitempty"`
	Model           string                  `json:"model"`
	ModelID         string                  `json:"modelId,omitempty"`
	FallbackModelID string                  `json:"fallbackModelId,omitempty"`
	ChannelIDs      []string                `json:"channelIds,omitempty"`
	ToolIDs         []string                `json:"toolIds,omitempty"`
	SkillIDs        []string                `json:"skillIds,omitempty"`
	AvatarColor     string                  `json:"avatarColor,omitempty"`
	System          bool                    `json:"system,omitempty"`
	Status          string                  `json:"status"`
	WorkspaceDir    string                  `json:"workspaceDir"`
	Env             map[string]string       `json:"env,omitempty"`        // per-agent env vars
	Heartbeat       *config.HeartbeatConfig `json:"heartbeat,omitempty"`  // built-in heartbeat config
	ToolPolicy      json.RawMessage         `json:"toolPolicy,omitempty"` // per-agent tool permission policy
}

func agentToInfo(a *agent.Agent) AgentInfo {
	var chIDs []string
	if len(a.Channels) > 0 {
		chIDs = make([]string, 0, len(a.Channels))
		for _, ch := range a.Channels {
			if ch.Enabled && ch.ID != "" {
				chIDs = append(chIDs, ch.ID)
			}
		}
	}
	return AgentInfo{
		ID:              a.ID,
		Name:            a.Name,
		Description:     a.Description,
		Model:           a.Model,
		ModelID:         a.ModelID,
		FallbackModelID: a.FallbackModelID,
		ChannelIDs:      chIDs,
		ToolIDs:         a.ToolIDs,
		SkillIDs:        a.SkillIDs,
		AvatarColor:     a.AvatarColor,
		System:          a.System,
		Status:          a.Status,
		WorkspaceDir:    a.WorkspaceDir,
		Env:             a.Env,
		Heartbeat:       a.Heartbeat,
		ToolPolicy:      a.ToolPolicyRaw,
	}
}

// List GET /api/agents
func (h *agentHandler) List(c *gin.Context) {
	agents := h.manager.List()
	result := make([]AgentInfo, 0, len(agents))
	for _, a := range agents {
		result = append(result, agentToInfo(a))
	}
	c.JSON(http.StatusOK, result)
}

// Create POST /api/agents — supports both legacy and new format
func (h *agentHandler) Create(c *gin.Context) {
	var req struct {
		ID              string          `json:"id" binding:"required"`
		Name            string          `json:"name" binding:"required"`
		Description     string          `json:"description"`
		Model           string          `json:"model"`
		ModelID         string          `json:"modelId"`
		FallbackModelID string          `json:"fallbackModelId"`
		ToolIDs         []string        `json:"toolIds"`
		SkillIDs        []string        `json:"skillIds"`
		AvatarColor     string          `json:"avatarColor"`
		ToolPolicy      json.RawMessage `json:"toolPolicy"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Resolve model: prefer modelId, fall back to model string, then default
	model := req.Model
	modelID := req.ModelID
	if modelID != "" {
		m := h.cfg.FindModel(modelID)
		if m == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown modelId: " + modelID})
			return
		}
		if model != "" && model != m.ID && model != m.Model && model != m.ProviderModel() {
			c.JSON(http.StatusBadRequest, gin.H{"error": "model does not match modelId"})
			return
		}
		model = m.ProviderModel()
	} else if model != "" {
		m := findModelByReference(h.cfg, model)
		if m == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown model: " + model})
			return
		}
		model = m.ProviderModel()
		modelID = m.ID
	} else if model == "" {
		if m := h.cfg.DefaultModel(); m != nil {
			model = m.ProviderModel()
			modelID = m.ID
		}
	}
	var toolPolicy json.RawMessage
	if len(req.ToolPolicy) > 0 && string(req.ToolPolicy) != "null" {
		if _, err := tools.DecodeToolPolicy(req.ToolPolicy); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid toolPolicy: " + err.Error()})
			return
		}
		toolPolicy = append(json.RawMessage(nil), req.ToolPolicy...)
	}

	a, err := h.manager.CreateWithOpts(agent.CreateOpts{
		ID:              req.ID,
		Name:            req.Name,
		Description:     req.Description,
		Model:           model,
		ModelID:         modelID,
		FallbackModelID: req.FallbackModelID,
		ToolIDs:         req.ToolIDs,
		SkillIDs:        req.SkillIDs,
		AvatarColor:     req.AvatarColor,
		ToolPolicyRaw:   toolPolicy,
	})
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, agentToInfo(a))
}

func findModelByReference(cfg *config.Config, ref string) *config.ModelEntry {
	for i := range cfg.Models {
		model := &cfg.Models[i]
		if ref == model.ID || ref == model.ProviderModel() || ref == model.Model {
			return model
		}
	}
	return nil
}

// Get GET /api/agents/:id
func (h *agentHandler) Get(c *gin.Context) {
	id := c.Param("id")
	a, ok := h.manager.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	c.JSON(http.StatusOK, agentToInfo(a))
}

// Update PATCH /api/agents/:id
func (h *agentHandler) Update(c *gin.Context) {
	id := c.Param("id")
	if _, ok := h.manager.Get(id); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	// Use raw map to distinguish "field absent" vs "field set to empty/null"
	var raw map[string]interface{}
	if err := c.ShouldBindJSON(&raw); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	opts := agent.UpdateOpts{}

	if v, ok := raw["name"]; ok {
		if s, ok := v.(string); ok {
			opts.Name = &s
		}
	}
	if v, ok := raw["description"]; ok {
		if s, ok := v.(string); ok {
			opts.Description = &s
		}
	}
	if v, ok := raw["modelId"]; ok {
		if s, ok := v.(string); ok {
			opts.ModelID = &s
			// Resolve modelId → provider/model string
			if s != "" {
				if m := h.cfg.FindModel(s); m != nil {
					pm := m.ProviderModel()
					opts.Model = &pm
				}
			}
		}
	}
	if v, ok := raw["fallbackModelId"]; ok {
		if v == nil {
			empty := ""
			opts.FallbackModelID = &empty
		} else if s, ok := v.(string); ok {
			if s != "" && h.cfg.FindModel(s) == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "unknown fallbackModelId: " + s})
				return
			}
			opts.FallbackModelID = &s
		}
	}
	if v, ok := raw["model"]; ok {
		if s, ok := v.(string); ok {
			opts.Model = &s
		}
	}
	if v, ok := raw["avatarColor"]; ok {
		if s, ok := v.(string); ok {
			opts.AvatarColor = &s
		}
	}
	if v, ok := raw["toolIds"]; ok {
		if arr, ok := v.([]interface{}); ok {
			ids := make([]string, 0, len(arr))
			for _, item := range arr {
				if s, ok := item.(string); ok {
					ids = append(ids, s)
				}
			}
			opts.ToolIDs = ids
		}
	}
	if v, ok := raw["skillIds"]; ok {
		if arr, ok := v.([]interface{}); ok {
			ids := make([]string, 0, len(arr))
			for _, item := range arr {
				if s, ok := item.(string); ok {
					ids = append(ids, s)
				}
			}
			opts.SkillIDs = ids
		}
	}
	if v, ok := raw["env"]; ok {
		// env is a map[string]string; nil value in JSON means "clear all"
		if v == nil {
			opts.Env = map[string]string{}
		} else if m, ok := v.(map[string]interface{}); ok {
			env := make(map[string]string, len(m))
			for k, val := range m {
				if s, ok := val.(string); ok {
					env[k] = s
				}
			}
			opts.Env = env
		}
	}
	if _, ok := raw["toolPolicy"]; ok {
		opts.ToolPolicySet = true
		if raw["toolPolicy"] == nil {
			opts.ToolPolicyRaw = nil
		} else {
			b, err := json.Marshal(raw["toolPolicy"])
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid toolPolicy: " + err.Error()})
				return
			}
			if _, err := tools.DecodeToolPolicy(b); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid toolPolicy: " + err.Error()})
				return
			}
			opts.ToolPolicyRaw = json.RawMessage(b)
		}
	}
	if _, ok := raw["heartbeat"]; ok {
		opts.HeartbeatSet = true
		if raw["heartbeat"] == nil {
			opts.Heartbeat = nil
		} else {
			b, err := json.Marshal(raw["heartbeat"])
			if err == nil {
				var hb config.HeartbeatConfig
				if json.Unmarshal(b, &hb) == nil {
					opts.Heartbeat = &hb
				}
			}
		}
	}

	if err := h.manager.UpdateAgent(id, opts); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// If heartbeat config changed, restart the heartbeat goroutine immediately.
	if opts.HeartbeatSet && h.pool != nil {
		h.pool.RestartAgentHeartbeat(id)
	}

	ag, _ := h.manager.Get(id)
	c.JSON(http.StatusOK, agentToInfo(ag))
}

// Delete DELETE /api/agents/:id
func (h *agentHandler) Delete(c *gin.Context) {
	id := c.Param("id")
	ag, ok := h.manager.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	// System agents cannot be deleted
	if ag.System {
		c.JSON(http.StatusForbidden, gin.H{"error": "系统内置成员不允许删除"})
		return
	}

	// Stop all Telegram bots for this agent before removing
	if h.botCtrl.Stop != nil {
		for _, ch := range ag.Channels {
			if ch.Type == "telegram" && ch.Enabled {
				h.botCtrl.Stop(id, ch.ID)
			}
		}
	}

	// Remove all cron jobs belonging to this agent
	if h.cronEngine != nil {
		for _, job := range h.cronEngine.ListJobsByAgent(id) {
			_ = h.cronEngine.Remove(job.ID)
		}
	}

	if err := h.manager.Remove(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// Start POST /api/agents/:id/start
func (h *agentHandler) Start(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{"message": "TODO: Phase 2"})
}

// Stop POST /api/agents/:id/stop
func (h *agentHandler) Stop(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{"message": "TODO: Phase 2"})
}

// Message POST /api/agents/:id/message
// 让一个 Agent 同步发消息给另一个 Agent，等待响应后返回。
// Body:   { "message": "...", "fromAgentId": "..." }
// Return: { "response": "..." }
func (h *agentHandler) Message(c *gin.Context) {
	targetID := c.Param("id")

	var req struct {
		Message     string `json:"message" binding:"required"`
		FromAgentID string `json:"fromAgentId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Verify target agent exists
	if _, ok := h.manager.Get(targetID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "target agent not found"})
		return
	}

	if h.pool == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent pool not initialized"})
		return
	}

	// Optionally prepend sender context so the target agent knows who is talking
	message := req.Message
	if req.FromAgentID != "" {
		if from, ok := h.manager.Get(req.FromAgentID); ok {
			message = "[来自 Agent「" + from.Name + "」的消息]\n" + req.Message
		}
	}

	response, err := h.pool.Run(c.Request.Context(), targetID, message)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"response": response})
}
