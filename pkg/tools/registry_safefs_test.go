// 26.5.10v2 — B001 path traversal regression at the tools layer.
//
// AI-callable tools (read/write/edit/grep/glob) historically resolved any
// AI-supplied path against r.workspaceDir but accepted absolute paths
// unchanged → AI / prompt injection could read /etc/passwd, write to
// /etc/cron.d, etc. After the safefs migration, all such paths must be
// either workspace-relative OR an absolute path that resolves under workspace.
package tools

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/artifact"
	"github.com/Zyling-ai/zyhive/pkg/project"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
)

func newRegistryAt(t *testing.T) (*Registry, string) {
	t.Helper()
	tmp := t.TempDir()
	r := New(tmp, filepath.Dir(tmp), "test-agent")
	return r, tmp
}

func TestB001Tools_ReadAbsoluteOutsideWorkspaceRejected(t *testing.T) {
	r, _ := newRegistryAt(t)
	_, err := r.handleReadWS(context.Background(),
		mustJSON(map[string]any{"file_path": "/etc/passwd"}))
	if err == nil {
		t.Fatal("read('/etc/passwd') accepted (B001 regression)")
	}
	if !strings.Contains(err.Error(), "outside workspace") {
		t.Errorf("expected 'outside workspace' in error, got: %v", err)
	}
}

func TestB001Tools_ReadRelativeEscapeRejected(t *testing.T) {
	r, _ := newRegistryAt(t)
	_, err := r.handleReadWS(context.Background(),
		mustJSON(map[string]any{"file_path": "../../etc/passwd"}))
	if err == nil {
		t.Fatal("read('../../etc/passwd') accepted (B001 regression)")
	}
}

func TestB001Tools_ReadSiblingPrefixBypassRejected(t *testing.T) {
	// Mirror the sibling-prefix attack at the tools level.
	root := t.TempDir()
	alice := filepath.Join(root, "alice", "workspace")
	evil := filepath.Join(root, "alice-evil", "workspace")
	for _, d := range []string{alice, evil} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(evil, "secret.md"), []byte("EVIL"), 0644); err != nil {
		t.Fatal(err)
	}
	r := New(alice, root, "alice")
	_, err := r.handleReadWS(context.Background(),
		mustJSON(map[string]any{"file_path": "../alice-evil/workspace/secret.md"}))
	if err == nil {
		t.Fatal("sibling-prefix bypass accepted (B001 regression — CRITICAL)")
	}
}

func TestB001Tools_WriteAbsoluteRejected(t *testing.T) {
	r, _ := newRegistryAt(t)
	_, err := r.handleWriteWS(context.Background(),
		mustJSON(map[string]any{
			"file_path": "/tmp/zyhive-poison-do-not-create.txt",
			"content":   "x",
		}))
	if err == nil {
		// Defensive cleanup in case the test fails:
		_ = os.Remove("/tmp/zyhive-poison-do-not-create.txt")
		t.Fatal("write('/tmp/...') accepted (B001 regression)")
	}
}

func TestB001Tools_LegitimateRelativePathOK(t *testing.T) {
	r, ws := newRegistryAt(t)
	if err := os.WriteFile(filepath.Join(ws, "ok.md"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := r.handleReadWS(context.Background(),
		mustJSON(map[string]any{"file_path": "ok.md"}))
	if err != nil {
		t.Fatalf("legit read failed: %v", err)
	}
	if !strings.Contains(out, "hello") {
		t.Errorf("expected file content in output, got: %q", out)
	}
}

func TestB001Tools_AbsolutePathInsideWorkspaceOK(t *testing.T) {
	// AI can still pass an absolute path IF it resolves inside workspace.
	// (Useful when AI gets a path from another tool's output.)
	r, ws := newRegistryAt(t)
	abs := filepath.Join(ws, "ok2.md")
	if err := os.WriteFile(abs, []byte("inside"), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := r.handleReadWS(context.Background(),
		mustJSON(map[string]any{"file_path": abs}))
	if err != nil {
		t.Fatalf("abs-path-inside-workspace rejected: %v", err)
	}
	if !strings.Contains(out, "inside") {
		t.Errorf("expected content, got: %q", out)
	}
}

func TestB001Tools_GrepAbsoluteOutsideRejected(t *testing.T) {
	r, _ := newRegistryAt(t)
	_, err := r.handleGrepWS(context.Background(),
		mustJSON(map[string]any{
			"path":    "/etc",
			"pattern": "root",
		}))
	if err == nil {
		t.Fatal("grep on /etc accepted (B001 regression)")
	}
}

func TestB001Tools_GlobAbsoluteOutsideRejected(t *testing.T) {
	r, _ := newRegistryAt(t)
	_, err := r.handleGlobWS(context.Background(),
		mustJSON(map[string]any{
			"base_dir": "/etc",
			"pattern":  "*.conf",
		}))
	if err == nil {
		t.Fatal("glob on /etc accepted (B001 regression)")
	}
}

func TestB001Tools_NullByteRejected(t *testing.T) {
	r, _ := newRegistryAt(t)
	_, err := r.handleReadWS(context.Background(),
		json.RawMessage(`{"file_path":"foo\u0000bar"}`))
	if err == nil {
		t.Fatal("NUL byte in path accepted (defense in depth)")
	}
}

func TestSendFileRejectsPathOutsideWorkspace(t *testing.T) {
	r, _ := newRegistryAt(t)
	outsidePath := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsidePath, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	r.fileSender = func(string) (string, error) {
		t.Fatal("file sender must not run for an outside path")
		return "", nil
	}

	_, err := r.handleSendFile(context.Background(), mustJSON(map[string]any{"path": outsidePath}))
	if err == nil || !strings.Contains(err.Error(), "outside workspace") {
		t.Fatalf("outside send_file path should be rejected, got %v", err)
	}
}

func TestSendFileAllowsPathInsideWorkspace(t *testing.T) {
	r, workspace := newRegistryAt(t)
	filePath := filepath.Join(workspace, "report.txt")
	if err := os.WriteFile(filePath, []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	var sentPath string
	r.fileSender = func(path string) (string, error) {
		sentPath = path
		return "sent", nil
	}

	result, err := r.handleSendFile(context.Background(), mustJSON(map[string]any{"path": "report.txt"}))
	if err != nil {
		t.Fatalf("workspace send_file failed: %v", err)
	}
	expectedPath, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if result != "sent" || sentPath != expectedPath {
		t.Fatalf("unexpected send result=%q path=%q", result, sentPath)
	}
}

func TestSendFileLargeFileUsesOneTimeArtifactURL(t *testing.T) {
	r, workspace := newRegistryAt(t)
	filePath := filepath.Join(workspace, "large.bin")
	file, err := os.Create(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(fileSizeLimit50MB + 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	tickets := artifact.NewTicketStore()
	r.serverBaseURL = "https://example.test"
	r.downloadTickets = tickets
	result, err := r.handleSendFile(context.Background(), mustJSON(map[string]any{"path": "large.bin"}))
	if err != nil {
		t.Fatal(err)
	}
	const marker = "下载链接："
	index := strings.Index(result, marker)
	if index < 0 {
		t.Fatalf("missing download link: %s", result)
	}
	downloadURL := strings.TrimSpace(result[index+len(marker):])
	parsed, err := url.Parse(downloadURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("path") != "" {
		t.Fatalf("download URL exposed a host path: %s", downloadURL)
	}
	resolved, err := tickets.Consume(parsed.Query().Get("id"), parsed.Query().Get("token"))
	if err != nil {
		t.Fatalf("generated ticket was invalid: %v", err)
	}
	expected, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != expected {
		t.Fatalf("resolved path=%q want=%q", resolved, expected)
	}
}

func TestShowImageUsesWorkspaceScopedMediaTicket(t *testing.T) {
	r, workspace := newRegistryAt(t)
	imagePath := filepath.Join(workspace, "preview.png")
	if err := os.WriteFile(imagePath, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	tickets := artifact.NewTicketStore()
	r.serverBaseURL = "https://example.test"
	r.downloadTickets = tickets

	result, err := r.handleShowImage(context.Background(), mustJSON(map[string]any{"path": "preview.png"}))
	if err != nil {
		t.Fatal(err)
	}
	const marker = "[media_url:"
	start := strings.Index(result, marker)
	end := strings.Index(result, "]")
	if start < 0 || end <= start {
		t.Fatalf("missing media URL marker: %s", result)
	}
	mediaURL := result[start+len(marker) : end]
	parsed, err := url.Parse(mediaURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/api/media" || parsed.Query().Get("path") != "" {
		t.Fatalf("unexpected media URL: %s", mediaURL)
	}
	if _, err := tickets.Consume(parsed.Query().Get("id"), parsed.Query().Get("token")); err != nil {
		t.Fatalf("generated media ticket was invalid: %v", err)
	}
}

func TestShowImageRejectsPathOutsideWorkspace(t *testing.T) {
	r, _ := newRegistryAt(t)
	outsidePath := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outsidePath, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := r.handleShowImage(context.Background(), mustJSON(map[string]any{"path": outsidePath}))
	if err == nil || !strings.Contains(err.Error(), "outside workspace") {
		t.Fatalf("outside image path should be rejected, got %v", err)
	}
}

func TestGrepRejectsFlagInjectionViaLeadingDashPattern(t *testing.T) {
	r, ws := newRegistryAt(t)
	target := filepath.Join(ws, "notes.txt")
	if err := os.WriteFile(target, []byte("normal line\n-V literal match\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// If grep did not pass "-e", "-V" would print grep's version instead of searching the file.
	out, err := r.handleGrepWS(context.Background(), mustJSON(map[string]any{
		"pattern": "-V",
		"path":    "notes.txt",
	}))
	if err != nil {
		t.Fatalf("grep with leading-dash pattern failed: %v", err)
	}
	if !strings.Contains(out, "-V literal match") {
		t.Fatalf("expected literal match for '-V', got: %q", out)
	}
	if strings.Contains(strings.ToLower(out), "gnu grep") || strings.Contains(strings.ToLower(out), "bsd grep") {
		t.Fatalf("grep interpreted pattern as CLI flag: %q", out)
	}
}

func TestGlobRejectsTraversalPattern(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "outside.txt"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(ws, root, "agent-1")
	_, err := r.handleGlobWS(context.Background(), mustJSON(map[string]any{
		"pattern": "../*",
	}))
	if err == nil {
		t.Fatal("glob with '../' traversal pattern should be rejected")
	}
}

func TestProjectToolsRejectSiblingPrefixAndTraversal(t *testing.T) {
	root := t.TempDir()
	pm := project.NewManager(root)
	if _, err := pm.Create(project.CreateOpts{ID: "proj", Name: "Proj", Editors: []string{"agent-1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.Create(project.CreateOpts{ID: "proj-secret", Name: "Secret"}); err != nil {
		t.Fatal(err)
	}
	secretProj, _ := pm.Get("proj-secret")
	if err := os.WriteFile(filepath.Join(secretProj.FilesDir, "top.txt"), []byte("TOPSECRET"), 0600); err != nil {
		t.Fatal(err)
	}

	r, _ := newRegistryAt(t)
	r.agentID = "agent-1"
	r.WithProjectAccess(pm)

	if _, err := r.handleProjectRead(context.Background(), mustJSON(map[string]any{
		"project_id": "proj",
		"file_path":  "../proj-secret/top.txt",
	})); err == nil {
		t.Fatal("project_read allowed sibling-prefix traversal")
	}
	if _, err := r.handleProjectWrite(context.Background(), mustJSON(map[string]any{
		"project_id": "proj",
		"file_path":  "../proj-secret/pwn.txt",
		"content":    "evil",
	})); err == nil {
		t.Fatal("project_write allowed sibling-prefix traversal")
	}
	if _, err := r.handleProjectGlob(context.Background(), mustJSON(map[string]any{
		"project_id": "proj",
		"pattern":    "../proj-secret/*",
	})); err == nil {
		t.Fatal("project_glob allowed traversal pattern")
	}
}

func TestSelfSkillToolsRejectTraversalIDs(t *testing.T) {
	r, ws := newRegistryAt(t)
	marker := filepath.Join(ws, "SOUL.md")
	if err := os.WriteFile(marker, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.handleSelfInstallSkill(context.Background(), mustJSON(map[string]any{
		"id":   "../escape",
		"name": "Evil",
	})); err == nil {
		t.Fatal("self_install_skill accepted traversal id")
	}
	if _, err := r.handleSelfUninstallSkill(context.Background(), mustJSON(map[string]any{
		"id": "../..",
	})); err == nil {
		t.Fatal("self_uninstall_skill accepted traversal id")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("workspace file damaged by traversal skill id: %v", err)
	}
}

func TestAgentSpawnRejectsOutsideAttachmentPath(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "outside.env"), []byte("SECRET=1"), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(ws, root, "agent-1")
	r.WithSubagentManager(subagent.New(func(ctx context.Context, agentID, model, sessionID, parentSessionID, task string) <-chan subagent.RunEvent {
		ch := make(chan subagent.RunEvent)
		close(ch)
		return ch
	}, filepath.Join(root, "subagents")))

	_, err := r.handleAgentSpawn(context.Background(), mustJSON(map[string]any{
		"agentId": "explore",
		"task":    "read attachment",
		"attachments": []map[string]any{
			{"name": "leak", "path": "../outside.env"},
		},
	}))
	if err == nil {
		t.Fatal("agent_spawn allowed reading attachment outside workspace")
	}
}

func TestSanitizeEnvStripsSecretsAndKeepsSafeVars(t *testing.T) {
	in := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/home/user",
		"HIVE_ROOT_PASS=dummy-value",
		"PASSWORD=dummy-value",
		"API_KEY=dummy-value",
		"GITHUB_PAT=dummy-value",
		"GH_TOKEN=dummy-value",
		"AWS_SECRET_ACCESS_KEY=dummy-value",
		"GEMINI_API_KEY=dummy-value",
		"FEISHU_APP_SECRET=dummy-value",
	}
	got := sanitizeEnv(in)
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "PATH=/usr/bin:/bin") || !strings.Contains(joined, "HOME=/home/user") {
		t.Fatalf("sanitizeEnv dropped safe vars: %v", got)
	}
	if len(got) != 2 {
		t.Fatalf("sanitizeEnv leaked sensitive vars: %v", got)
	}
}
