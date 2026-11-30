package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/gin-gonic/gin"
)

func TestSecurityHeadersMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(securityHeadersMiddleware())
	r.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ping", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200", w.Code)
	}
	for k, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
	} {
		if got := w.Header().Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("unexpected CSP: %q", csp)
	}
}

func TestProviderEmbedModelPersistence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfgPath := filepath.Join(t.TempDir(), "zyhive.json")
	cfg := config.Default()
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	h := &providerHandler{cfg: cfg, configPath: cfgPath}

	r := gin.New()
	r.GET("/providers", h.List)
	r.POST("/providers", h.Create)
	r.PUT("/providers/:id", h.Update)

	// Create provider with embedModel
	createBody := bytes.NewBufferString(`{"name":"Local Ollama","provider":"ollama","baseUrl":"http://127.0.0.1:11434","embedModel":"nomic-embed-text"}`)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/providers", createBody))
	if w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		Provider struct {
			ID         string `json:"id"`
			EmbedModel string `json:"embedModel"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Provider.EmbedModel != "nomic-embed-text" {
		t.Fatalf("created embedModel=%q, want nomic-embed-text", created.Provider.EmbedModel)
	}

	// List returns embedModel
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers", nil))
	var listed struct {
		Providers []struct {
			ID         string `json:"id"`
			EmbedModel string `json:"embedModel"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Providers) != 1 || listed.Providers[0].EmbedModel != "nomic-embed-text" {
		t.Fatalf("listed providers=%+v, want embedModel=nomic-embed-text", listed.Providers)
	}

	// Update embedModel
	updateBody := bytes.NewBufferString(`{"embedModel":"mxbai-embed-large"}`)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/providers/"+created.Provider.ID, updateBody))
	if w.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}
	var updated struct {
		Provider struct {
			EmbedModel string `json:"embedModel"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Provider.EmbedModel != "mxbai-embed-large" {
		t.Fatalf("updated embedModel=%q, want mxbai-embed-large", updated.Provider.EmbedModel)
	}
}
