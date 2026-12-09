package skill

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSkillDirRejectsTraversalIDs(t *testing.T) {
	ws := t.TempDir()
	victim := filepath.Join(ws, "SOUL.md")
	if err := os.WriteFile(victim, []byte("precious"), 0644); err != nil {
		t.Fatal(err)
	}

	badIDs := []string{
		"",
		".",
		"..",
		"../..",
		"../escape",
		"a/b",
		`a\b`,
		"/etc/passwd",
		"bad\x00id",
	}

	for _, id := range badIDs {
		if _, err := SkillDir(ws, id); err == nil {
			t.Errorf("SkillDir(%q) unexpectedly succeeded", id)
		}
		if _, err := ReadSkill(ws, id); err == nil {
			t.Errorf("ReadSkill(%q) unexpectedly succeeded", id)
		}
		if err := WriteSkill(ws, Meta{ID: id, Name: "evil"}); err == nil {
			t.Errorf("WriteSkill(%q) unexpectedly succeeded", id)
		}
		if err := RemoveSkill(ws, id); err == nil {
			t.Errorf("RemoveSkill(%q) unexpectedly succeeded", id)
		}
		if prompt := SkillPrompt(ws, id); prompt != "" {
			t.Errorf("SkillPrompt(%q) = %q, want empty", id, prompt)
		}
	}

	// Verify parent workspace file was never touched or removed.
	data, err := os.ReadFile(victim)
	if err != nil || string(data) != "precious" {
		t.Fatalf("workspace victim file damaged: err=%v content=%q", err, string(data))
	}
}
