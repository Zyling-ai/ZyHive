package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/tools"
)

type captureSystemLLM struct {
	gotSystem string
}

func (c *captureSystemLLM) Stream(_ context.Context, req *llm.ChatRequest) (<-chan llm.StreamEvent, error) {
	c.gotSystem = req.System
	ch := make(chan llm.StreamEvent, 2)
	ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "ok"}
	ch <- llm.StreamEvent{Type: llm.EventStop, StopReason: "end_turn"}
	close(ch)
	return ch, nil
}

func TestBuildPublicSystemPrompt_ExcludesPrivateFiles(t *testing.T) {
	ws := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("IDENTITY.md", "PUBLIC_IDENTITY_NAME")
	mustWrite("SOUL.md", "PUBLIC_SOUL_TONE")
	mustWrite("PUBLIC.md", "PUBLIC_FAQ_INFO")
	mustWrite("memory/core/owner-profile.md", "SECRET_OWNER_PHONE_1380000")
	mustWrite("memory/core/user-profile.md", "SECRET_USER_PROFILE")
	mustWrite("memory/INDEX.md", "SECRET_MEMORY_INDEX")
	mustWrite("MEMORY.md", "SECRET_LEGACY_MEMORY")
	mustWrite("network/INDEX.md", "SECRET_CONTACT_LIST")
	mustWrite("network/RELATIONS.md", "SECRET_RELATIONS_TABLE")
	mustWrite("conversations/INDEX.md", "SECRET_CONVERSATION_LOG")
	mustWrite("AGENTS.md", "SECRET_INTERNAL_PLAYBOOK")

	got, err := BuildPublicSystemPrompt(ws)
	if err != nil {
		t.Fatalf("BuildPublicSystemPrompt error: %v", err)
	}

	for _, want := range []string{"PUBLIC_IDENTITY_NAME", "PUBLIC_SOUL_TONE", "PUBLIC_FAQ_INFO"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected public prompt to include %q", want)
		}
	}
	for _, forbidden := range []string{
		"SECRET_OWNER_PHONE_1380000",
		"SECRET_USER_PROFILE",
		"SECRET_MEMORY_INDEX",
		"SECRET_LEGACY_MEMORY",
		"SECRET_CONTACT_LIST",
		"SECRET_RELATIONS_TABLE",
		"SECRET_CONVERSATION_LOG",
		"SECRET_INTERNAL_PLAYBOOK",
		"zyhive --help",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("public prompt leaked private content %q", forbidden)
		}
	}
}

func TestRunner_PublicMode_ExcludesEnvAndWorkspaceMetadata(t *testing.T) {
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "IDENTITY.md"), []byte("HelperBot"), 0o600)
	_ = os.MkdirAll(filepath.Join(ws, "memory", "core"), 0o700)
	_ = os.WriteFile(filepath.Join(ws, "memory", "core", "owner-profile.md"), []byte("OWNER_TOP_SECRET"), 0o600)

	mockLLM := &captureSystemLLM{}
	r := New(Config{
		AgentID:             "public-agent",
		WorkspaceDir:        ws,
		Model:               "test/model",
		LLM:                 mockLLM,
		Tools:               tools.New(ws, ws, "public-agent"),
		SupportsTools:       false,
		PublicMode:          true,
		ProjectContext:      "PRIVATE_PROJECT_LIST",
		CapabilitiesContext: "PRIVATE_CAPABILITIES",
		AgentEnv:            map[string]string{"INTERNAL_DB_SECRET": "x"},
	})

	for range r.Run(context.Background(), "hello") {
	}

	for _, forbidden := range []string{
		"OWNER_TOP_SECRET",
		"PRIVATE_PROJECT_LIST",
		"PRIVATE_CAPABILITIES",
		"INTERNAL_DB_SECRET",
		ws,
	} {
		if strings.Contains(mockLLM.gotSystem, forbidden) {
			t.Errorf("PublicMode runner leaked %q in system prompt", forbidden)
		}
	}
	if !strings.Contains(mockLLM.gotSystem, "HelperBot") {
		t.Errorf("expected PublicMode runner to include IDENTITY.md")
	}
}
