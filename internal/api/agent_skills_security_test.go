package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAgentSkillsAPIRejectsTraversalIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mgr, aliceWS := setupSecurityTestEnv(t)
	h := newAgentSkillHandler(mgr)

	r := gin.New()
	r.POST("/api/agents/:id/skills", h.Create)
	r.PATCH("/api/agents/:id/skills/:skillId", h.Update)
	r.DELETE("/api/agents/:id/skills/:skillId", h.Delete)

	// POST with traversal meta.id must be rejected with 400.
	for _, badID := range []string{"..", "../escape", "a/b", "/etc/passwd"} {
		body := `{"meta":{"id":"` + badID + `","name":"Bad"},"promptContent":"evil"}`
		req := httptest.NewRequest(http.MethodPost, "/api/agents/alice/skills", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST skill id=%q got status %d, want 400 (body=%s)", badID, w.Code, w.Body.String())
		}
	}

	// Direct handler call with traversal skillId param must be rejected with 400 and never delete workspace files.
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{
			{Key: "id", Value: "alice"},
			{Key: "skillId", Value: ".."},
		}
		c.Request = httptest.NewRequest(method, "/api/agents/alice/skills/..", strings.NewReader(`{}`))
		c.Request.Header.Set("Content-Type", "application/json")
		if method == http.MethodPatch {
			h.Update(c)
		} else {
			h.Delete(c)
		}
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s skillId='..' got status %d, want 400", method, w.Code)
		}
	}

	if _, err := os.Stat(filepath.Join(aliceWS, "ok.md")); err != nil {
		t.Fatalf("workspace file was damaged by traversal skill request: %v", err)
	}
}
