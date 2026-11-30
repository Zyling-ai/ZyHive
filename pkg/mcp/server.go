package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// ServerTool is one capability published by ZyHive's built-in MCP Server.
type ServerTool struct {
	Tool    Tool
	Handler func(ctx context.Context, args json.RawMessage) (string, error)
}

// Server exposes ZyHive team capabilities over MCP Streamable HTTP (JSON-RPC 2.0).
// External clients (Claude Code, Cursor, Antigravity, Codex) connect to
// POST /api/mcp with Authorization: Bearer <admin-token>.
type Server struct {
	info  Implementation
	tools []ServerTool
	byKey map[string]ServerTool
}

// NewServer constructs a ZyHive MCP Server with the given server identity.
func NewServer(name, version string) *Server {
	if name == "" {
		name = "zyhive"
	}
	if version == "" {
		version = "2.0"
	}
	return &Server{
		info:  Implementation{Name: name, Version: version},
		byKey: make(map[string]ServerTool),
	}
}

// RegisterTool publishes a tool on the ZyHive MCP Server.
func (s *Server) RegisterTool(st ServerTool) {
	if len(st.Tool.InputSchema) == 0 {
		st.Tool.InputSchema = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	s.tools = append(s.tools, st)
	s.byKey[st.Tool.Name] = st
}

// ServeHTTP handles MCP Streamable HTTP JSON-RPC 2.0 requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2*1024*1024))
	if err != nil {
		writeRPCError(w, nil, -32700, "failed to read request body")
		return
	}

	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeRPCError(w, nil, -32700, "parse error: "+err.Error())
		return
	}

	// Notifications carry no ID — acknowledge with 202 Accepted.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.Header().Set("MCP-Protocol-Version", ProtocolVersion)
		w.WriteHeader(http.StatusAccepted)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("MCP-Protocol-Version", ProtocolVersion)

	switch req.Method {
	case "initialize":
		writeRPCResult(w, req.ID, InitializeResult{
			ProtocolVersion: ProtocolVersion,
			Capabilities: map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			ServerInfo: s.info,
		})
	case "ping":
		writeRPCResult(w, req.ID, map[string]any{})
	case "tools/list":
		defs := make([]Tool, 0, len(s.tools))
		for _, st := range s.tools {
			defs = append(defs, st.Tool)
		}
		writeRPCResult(w, req.ID, ListToolsResult{Tools: defs})
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			writeRPCError(w, req.ID, -32602, "invalid tools/call params")
			return
		}
		st, ok := s.byKey[params.Name]
		if !ok {
			writeRPCError(w, req.ID, -32602, fmt.Sprintf("unknown tool: %s", params.Name))
			return
		}
		out, callErr := st.Handler(r.Context(), params.Arguments)
		if callErr != nil {
			writeRPCResult(w, req.ID, CallToolResult{
				Content: []ContentBlock{{Type: "text", Text: callErr.Error()}},
				IsError: true,
			})
			return
		}
		writeRPCResult(w, req.ID, CallToolResult{
			Content: []ContentBlock{{Type: "text", Text: out}},
		})
	default:
		writeRPCError(w, req.ID, -32601, "method not found: "+req.Method)
	}
}

func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	raw, _ := json.Marshal(result)
	resp := RPCResponse{JSONRPC: "2.0", ID: id, Result: raw}
	_ = json.NewEncoder(w).Encode(resp)
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	resp := RPCResponse{JSONRPC: "2.0", ID: id, Error: &RPCError{Code: code, Message: msg}}
	_ = json.NewEncoder(w).Encode(resp)
}
