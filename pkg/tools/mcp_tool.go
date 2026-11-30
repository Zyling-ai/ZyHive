package tools

import (
	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/mcp"
)

// WithMCPManager mounts all currently discovered tools from external MCP
// servers into this Registry as mcp__<serverId>__<toolName>. Because they are
// registered via r.register before ConfigureGovernance, every MCP tool call is
// automatically governed by ZyHive's ToolPolicy (including group:mcp), approval
// broker (policy=ask), and ToolAudit log.
func (r *Registry) WithMCPManager(mgr *mcp.Manager) *Registry {
	if mgr == nil {
		return r
	}
	for _, b := range mgr.ToolBindings() {
		r.register(llm.ToolDef{
			Name:        b.FullName,
			Description: b.Description,
			InputSchema: b.InputSchema,
		}, b.Invoke)
	}
	return r
}
