// Package skill manages per-agent skills following the open Agent Skills
// standard (SKILL.md with YAML frontmatter + optional scripts/ and references/)
// while maintaining full backward compatibility with legacy skill.json metadata.
//
// Supported layouts under {workspaceDir}/skills/{skillId}/:
//   - Standard Agent Skill: SKILL.md (with YAML frontmatter: name, description, ...)
//     plus optional scripts/, references/, assets/
//   - Legacy ZyHive Skill:  skill.json + SKILL.md
package skill

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Zyling-ai/zyhive/pkg/safefs"
	"gopkg.in/yaml.v3"
)

// Meta holds the normalized metadata for a single skill.
type Meta struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Icon         string   `json:"icon"`
	Category     string   `json:"category"`
	Description  string   `json:"description"`
	Enabled      bool     `json:"enabled"`
	InstalledAt  string   `json:"installedAt"`
	Source       string   `json:"source"` // "local" | "agentskills" | "url"
	AllowedTools []string `json:"allowedTools,omitempty"`
	Scripts      []string `json:"scripts,omitempty"`
	References   []string `json:"references,omitempty"`
	Standard     bool     `json:"standard,omitempty"` // true when loaded from SKILL.md frontmatter without skill.json
}

type frontmatter struct {
	Name         string `yaml:"name"`
	Description  string `yaml:"description"`
	Version      string `yaml:"version"`
	Category     string `yaml:"category"`
	Icon         string `yaml:"icon"`
	AllowedTools any    `yaml:"allowed-tools"`
}

// SkillDir validates skillID as a single safe path segment and returns the
// confined directory path under {workspaceDir}/skills/{skillID}.
func SkillDir(workspaceDir, skillID string) (string, error) {
	dir, err := safefs.ConfineResource(filepath.Join(workspaceDir, "skills"), skillID)
	if err != nil {
		return "", fmt.Errorf("invalid skill id %q: %w", skillID, err)
	}
	return dir, nil
}

// ParseFrontmatter extracts YAML frontmatter from a SKILL.md document and
// returns (frontmatter, markdownBody, hasFrontmatter).
func ParseFrontmatter(content string) (frontmatter, string, bool) {
	trimmed := strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(trimmed, "---\n") && !strings.HasPrefix(trimmed, "---\r\n") {
		return frontmatter{}, content, false
	}
	rest := trimmed[3:]
	rest = strings.TrimPrefix(rest, "\r")
	rest = strings.TrimPrefix(rest, "\n")

	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		return frontmatter{}, content, false
	}
	yamlText := rest[:endIdx]
	body := rest[endIdx+4:]
	body = strings.TrimPrefix(body, "\r")
	body = strings.TrimPrefix(body, "\n")

	var fm frontmatter
	if err := yaml.Unmarshal([]byte(yamlText), &fm); err != nil {
		return frontmatter{}, content, false
	}
	return fm, strings.TrimSpace(body), true
}

func parseAllowedTools(v any) []string {
	switch raw := v.(type) {
	case string:
		fields := strings.Fields(strings.ReplaceAll(raw, ",", " "))
		if len(fields) == 0 {
			return nil
		}
		return fields
	case []any:
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func listSubdirFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// ScanSkills discovers all valid skills under workspaceDir/skills/ (both
// standard SKILL.md folders and legacy skill.json folders).
func ScanSkills(workspaceDir string) ([]Meta, error) {
	dir := filepath.Join(workspaceDir, "skills")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Meta{}, nil
		}
		return nil, err
	}

	var metas []Meta
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		m, err := ReadSkill(workspaceDir, e.Name())
		if err != nil {
			continue
		}
		metas = append(metas, *m)
	}
	if metas == nil {
		metas = []Meta{}
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].ID < metas[j].ID })
	return metas, nil
}

// ReadSkill reads a single skill's metadata from skill.json and/or SKILL.md
// YAML frontmatter. A folder containing only a standard SKILL.md is fully valid.
func ReadSkill(workspaceDir, skillID string) (*Meta, error) {
	dir, err := SkillDir(workspaceDir, skillID)
	if err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(dir, "skill.json")
	mdPath := filepath.Join(dir, "SKILL.md")

	var m Meta
	hasJSON := false
	if data, err := os.ReadFile(jsonPath); err == nil {
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, err
		}
		hasJSON = true
	}

	mdBytes, mdErr := os.ReadFile(mdPath)
	if !hasJSON && mdErr != nil {
		return nil, mdErr
	}

	if mdErr == nil {
		if fm, _, ok := ParseFrontmatter(string(mdBytes)); ok {
			if m.Name == "" && fm.Name != "" {
				m.Name = fm.Name
			}
			if m.Description == "" && fm.Description != "" {
				m.Description = fm.Description
			}
			if m.Version == "" && fm.Version != "" {
				m.Version = fm.Version
			}
			if m.Category == "" && fm.Category != "" {
				m.Category = fm.Category
			}
			if m.Icon == "" && fm.Icon != "" {
				m.Icon = fm.Icon
			}
			if len(m.AllowedTools) == 0 {
				m.AllowedTools = parseAllowedTools(fm.AllowedTools)
			}
		}
	}

	if m.ID == "" {
		m.ID = skillID
	}
	if m.Name == "" {
		m.Name = skillID
	}
	if !hasJSON {
		m.Enabled = true
		m.Standard = true
		if m.Source == "" {
			m.Source = "agentskills"
		}
		if m.Version == "" {
			m.Version = "1.0.0"
		}
	}

	m.Scripts = listSubdirFiles(filepath.Join(dir, "scripts"))
	m.References = listSubdirFiles(filepath.Join(dir, "references"))
	return &m, nil
}

// WriteSkill writes skill.json for a skill (creates directories if needed).
func WriteSkill(workspaceDir string, meta Meta) error {
	dir, err := SkillDir(workspaceDir, meta.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "skill.json"), data, 0644)
}

// RemoveSkill deletes the skill directory (and all its files).
func RemoveSkill(workspaceDir, skillID string) error {
	dir, err := SkillDir(workspaceDir, skillID)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// SkillPrompt reads SKILL.md for a skill and returns its content.
// Returns "" if the file does not exist or skillID is invalid.
func SkillPrompt(workspaceDir, skillID string) string {
	dir, err := SkillDir(workspaceDir, skillID)
	if err != nil {
		return ""
	}
	mdPath := filepath.Join(dir, "SKILL.md")
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return ""
	}
	return string(data)
}
