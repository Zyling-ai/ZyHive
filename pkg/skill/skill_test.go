package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanSkills_StandardAgentSkillWithoutSkillJSON(t *testing.T) {
	ws := t.TempDir()
	skillDir := filepath.Join(ws, "skills", "code-review")
	if err := os.MkdirAll(filepath.Join(skillDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(skillDir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	md := `---
name: Code Review
description: Performs structured security and maintainability code reviews.
category: engineering
allowed-tools: read grep glob
---

# Code Review Guide
Always check error handling and race conditions.
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(skillDir, "scripts", "lint.sh"), []byte("#!/bin/sh\n"), 0o755)
	_ = os.WriteFile(filepath.Join(skillDir, "references", "checklist.md"), []byte("# Checklist\n"), 0o644)

	metas, err := ScanSkills(ws)
	if err != nil {
		t.Fatalf("ScanSkills: %v", err)
	}
	if len(metas) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(metas))
	}
	m := metas[0]
	if m.ID != "code-review" || m.Name != "Code Review" || !m.Enabled || !m.Standard {
		t.Fatalf("unexpected meta: %+v", m)
	}
	if m.Source != "agentskills" || m.Category != "engineering" {
		t.Fatalf("unexpected source/category: %+v", m)
	}
	if len(m.AllowedTools) != 3 || m.AllowedTools[0] != "read" {
		t.Fatalf("unexpected allowed tools: %+v", m.AllowedTools)
	}
	if len(m.Scripts) != 1 || m.Scripts[0] != "lint.sh" || len(m.References) != 1 || m.References[0] != "checklist.md" {
		t.Fatalf("expected scripts and references discovered, got %+v", m)
	}

	if err := RebuildIndex(ws); err != nil {
		t.Fatalf("RebuildIndex: %v", err)
	}
	idx, err := os.ReadFile(filepath.Join(ws, "skills", "INDEX.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(idx)
	if !strings.Contains(s, "skills/code-review/SKILL.md") || !strings.Contains(s, "scripts(1), references(1)") {
		t.Fatalf("unexpected INDEX.md:\n%s", s)
	}
}
