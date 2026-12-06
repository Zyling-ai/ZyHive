// internal/api/connectors.go — Zero-code Enterprise HTTP Business Connectors CRUD & live test.
//
// Routes:
//   GET    /api/connectors          — list configured enterprise HTTP business connectors
//   POST   /api/connectors          — create a connector (exposed to agents as biz__<id>)
//   PATCH  /api/connectors/:id      — update a connector (preserves masked secret headers)
//   DELETE /api/connectors/:id      — delete a connector
//   POST   /api/connectors/:id/test — execute a live probe call with sample params
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/tools"
	"github.com/gin-gonic/gin"
)

var errConnectorNotFound = errors.New("enterprise connector not found")

type connectorHandler struct {
	cfg     *config.Config
	cfgPath string
}

type connectorView struct {
	config.EnterpriseConnectorEntry
	ToolName string `json:"toolName"`
}

func sanitizeConnector(c config.EnterpriseConnectorEntry) connectorView {
	out := c
	out.Headers = maskHeaders(c.Headers)
	return connectorView{
		EnterpriseConnectorEntry: out,
		ToolName:                 tools.ConnectorToolName(c.ID),
	}
}

// List GET /api/connectors
func (h *connectorHandler) List(c *gin.Context) {
	snapshot, err := config.Snapshot(h.cfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	list := make([]connectorView, 0, len(snapshot.EnterpriseConnectors))
	for _, entry := range snapshot.EnterpriseConnectors {
		list = append(list, sanitizeConnector(entry))
	}
	c.JSON(http.StatusOK, gin.H{"connectors": list})
}

// Create POST /api/connectors
func (h *connectorHandler) Create(c *gin.Context) {
	var body config.EnterpriseConnectorEntry
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.URL = strings.TrimSpace(body.URL)
	body.Method = strings.ToUpper(strings.TrimSpace(body.Method))
	if body.Method == "" {
		body.Method = http.MethodGet
	}
	switch body.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported HTTP method: " + body.Method})
		return
	}
	if body.Name == "" || body.URL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name and url are required"})
		return
	}
	if !strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url must start with http:// or https://"})
		return
	}
	if strings.TrimSpace(body.ID) == "" {
		body.ID = "biz-" + config.RandID()
	} else {
		body.ID = strings.TrimSpace(body.ID)
	}
	if body.Category == "" {
		body.Category = "custom"
	}
	if body.Status == "" {
		body.Status = "untested"
	}

	err := config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		for _, existing := range candidate.EnterpriseConnectors {
			if existing.ID == body.ID {
				return errors.New("connector id already exists: " + body.ID)
			}
		}
		candidate.EnterpriseConnectors = append(candidate.EnterpriseConnectors, body)
		return nil
	})
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "already exists") {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"connector": sanitizeConnector(body)})
}

// Update PATCH /api/connectors/:id
func (h *connectorHandler) Update(c *gin.Context) {
	id := c.Param("id")
	var patch struct {
		Name                *string                 `json:"name"`
		Description         *string                 `json:"description"`
		Category            *string                 `json:"category"`
		Method              *string                 `json:"method"`
		URL                 *string                 `json:"url"`
		Headers             map[string]string       `json:"headers"`
		Params              []config.ConnectorParam `json:"params"`
		BodyTemplate        *string                 `json:"bodyTemplate"`
		AllowPrivateNetwork *bool                   `json:"allowPrivateNetwork"`
		ReadOnly            *bool                   `json:"readOnly"`
		TimeoutSec          *int                    `json:"timeoutSec"`
		Enabled             *bool                   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&patch); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}

	var updated config.EnterpriseConnectorEntry
	err := config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		for i := range candidate.EnterpriseConnectors {
			if candidate.EnterpriseConnectors[i].ID != id {
				continue
			}
			item := &candidate.EnterpriseConnectors[i]
			if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
				item.Name = strings.TrimSpace(*patch.Name)
			}
			if patch.Description != nil {
				item.Description = strings.TrimSpace(*patch.Description)
			}
			if patch.Category != nil && strings.TrimSpace(*patch.Category) != "" {
				item.Category = strings.TrimSpace(*patch.Category)
			}
			if patch.Method != nil && strings.TrimSpace(*patch.Method) != "" {
				item.Method = strings.ToUpper(strings.TrimSpace(*patch.Method))
			}
			if patch.URL != nil && strings.TrimSpace(*patch.URL) != "" {
				item.URL = strings.TrimSpace(*patch.URL)
			}
			if patch.Headers != nil {
				merged := make(map[string]string, len(patch.Headers))
				for k, v := range patch.Headers {
					if ismasked(v) {
						if prev, ok := item.Headers[k]; ok {
							merged[k] = prev
							continue
						}
					}
					merged[k] = v
				}
				item.Headers = merged
			}
			if patch.Params != nil {
				item.Params = patch.Params
			}
			if patch.BodyTemplate != nil {
				item.BodyTemplate = *patch.BodyTemplate
			}
			if patch.AllowPrivateNetwork != nil {
				item.AllowPrivateNetwork = *patch.AllowPrivateNetwork
			}
			if patch.ReadOnly != nil {
				item.ReadOnly = *patch.ReadOnly
			}
			if patch.TimeoutSec != nil {
				item.TimeoutSec = *patch.TimeoutSec
			}
			if patch.Enabled != nil {
				item.Enabled = *patch.Enabled
			}
			updated = *item
			return nil
		}
		return errConnectorNotFound
	})
	if errors.Is(err, errConnectorNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "connector not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"connector": sanitizeConnector(updated)})
}

// Delete DELETE /api/connectors/:id
func (h *connectorHandler) Delete(c *gin.Context) {
	id := c.Param("id")
	err := config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		found := false
		next := make([]config.EnterpriseConnectorEntry, 0, len(candidate.EnterpriseConnectors))
		for _, item := range candidate.EnterpriseConnectors {
			if item.ID == id {
				found = true
				continue
			}
			next = append(next, item)
		}
		if !found {
			return errConnectorNotFound
		}
		candidate.EnterpriseConnectors = next
		return nil
	})
	if errors.Is(err, errConnectorNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "connector not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// Test POST /api/connectors/:id/test
func (h *connectorHandler) Test(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		Params map[string]any `json:"params"`
	}
	_ = c.ShouldBindJSON(&req)

	snapshot, err := config.Snapshot(h.cfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var entry *config.EnterpriseConnectorEntry
	for i := range snapshot.EnterpriseConnectors {
		if snapshot.EnterpriseConnectors[i].ID == id {
			cp := snapshot.EnterpriseConnectors[i]
			entry = &cp
			break
		}
	}
	if entry == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "connector not found"})
		return
	}

	rawArgs, _ := json.Marshal(req.Params)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()

	start := time.Now()
	output, execErr := tools.ExecuteEnterpriseConnector(ctx, *entry, rawArgs)
	latencyMs := time.Since(start).Milliseconds()

	status := "ok"
	errMsg := ""
	if execErr != nil {
		status = "error"
		errMsg = execErr.Error()
	}

	_ = config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		for i := range candidate.EnterpriseConnectors {
			if candidate.EnterpriseConnectors[i].ID == id {
				candidate.EnterpriseConnectors[i].Status = status
				return nil
			}
		}
		return nil
	})

	c.JSON(http.StatusOK, gin.H{
		"status":    status,
		"latencyMs": latencyMs,
		"output":    output,
		"error":     errMsg,
	})
}
