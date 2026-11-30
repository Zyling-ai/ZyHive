// Package mcp implements the Model Context Protocol (MCP) Client (stdio &
// Streamable HTTP) and ZyHive's own MCP Server for bidirectional AI ecosystem
// interoperability.
package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ProtocolVersion is the MCP specification revision advertised during handshake.
const ProtocolVersion = "2025-11-25"

// MaxToolOutputBytes caps MCP tool output so external servers cannot OOM the
// ZyHive process or blow out an agent's context window.
const MaxToolOutputBytes = 64 * 1024

// RPCRequest is a JSON-RPC 2.0 request or notification (ID == nil for notifications).
type RPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// RPCError is a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("mcp rpc error %d: %s", e.Code, e.Message)
}

// RPCResponse is a JSON-RPC 2.0 response.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Implementation identifies a client or server during MCP initialize.
type Implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// InitializeResult is returned by the MCP initialize method.
type InitializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities,omitempty"`
	ServerInfo      Implementation `json:"serverInfo"`
}

// Tool describes a single MCP tool returned by tools/list.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ListToolsResult is the payload of tools/list.
type ListToolsResult struct {
	Tools []Tool `json:"tools"`
}

// ContentBlock is one content entry in tools/call results.
type ContentBlock struct {
	Type     string `json:"type"` // "text" | "image" | "resource"
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

// CallToolResult is the payload of tools/call.
type CallToolResult struct {
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

// FormatResult converts a CallToolResult into a bounded plain string suitable
// for returning to an agent's LLM context.
func FormatResult(res *CallToolResult) string {
	if res == nil {
		return ""
	}
	var parts []string
	for _, b := range res.Content {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		case "image":
			parts = append(parts, fmt.Sprintf("[image: %s (%d bytes base64)]", b.MimeType, len(b.Data)))
		default:
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
	}
	out := strings.Join(parts, "\n")
	if len(out) > MaxToolOutputBytes {
		out = out[:MaxToolOutputBytes] + "\n...[MCP output truncated]"
	}
	return out
}

// SanitizeToolSegment normalizes a server or tool identifier into a safe
// provider-compatible function name segment ([a-zA-Z0-9_-]).
func SanitizeToolSegment(s string) string {
	var sb strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			sb.WriteRune(r)
		default:
			sb.WriteByte('_')
		}
	}
	out := strings.Trim(sb.String(), "_")
	if out == "" {
		return "mcp"
	}
	return out
}

// NamespacedToolName returns the canonical ZyHive tool name for an MCP tool:
// mcp__<serverID>__<toolName>.
func NamespacedToolName(serverID, toolName string) string {
	return "mcp__" + SanitizeToolSegment(serverID) + "__" + SanitizeToolSegment(toolName)
}
