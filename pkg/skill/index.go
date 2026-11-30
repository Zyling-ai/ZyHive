// Package skill — progressive-disclosure skill INDEX.md builder.
package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RebuildIndex scans all installed skills in workspaceDir/skills/ and writes
// workspaceDir/skills/INDEX.md with progressive-disclosure instructions so the
// agent reads a skill's SKILL.md only when relevant.
func RebuildIndex(workspaceDir string) error {
	metas, err := ScanSkills(workspaceDir)
	if err != nil {
		return err
	}

	var sb strings.Builder
	sb.WriteString("## 已安装技能（Agent Skills · 按需披露）\n\n")
	sb.WriteString("当任务与下列技能相关时，请先用 `read` 读取对应 `SKILL.md` 获取完整说明与流程。\n\n")
	sb.WriteString("| 技能 | 描述 | 路径 | 附带资源 |\n")
	sb.WriteString("|------|------|------|----------|\n")
	for _, m := range metas {
		if !m.Enabled {
			continue
		}
		desc := strings.ReplaceAll(strings.TrimSpace(m.Description), "\n", " ")
		runes := []rune(desc)
		if len(runes) > 80 {
			desc = string(runes[:80]) + "…"
		}
		var extras []string
		if len(m.Scripts) > 0 {
			extras = append(extras, fmt.Sprintf("scripts(%d)", len(m.Scripts)))
		}
		if len(m.References) > 0 {
			extras = append(extras, fmt.Sprintf("references(%d)", len(m.References)))
		}
		extraStr := "-"
		if len(extras) > 0 {
			extraStr = strings.Join(extras, ", ")
		}
		sb.WriteString(fmt.Sprintf("| %s | %s | `skills/%s/SKILL.md` | %s |\n",
			m.Name, desc, m.ID, extraStr))
	}

	indexPath := filepath.Join(workspaceDir, "skills", "INDEX.md")
	if err := os.MkdirAll(filepath.Dir(indexPath), 0755); err != nil {
		return err
	}
	return os.WriteFile(indexPath, []byte(sb.String()), 0644)
}
