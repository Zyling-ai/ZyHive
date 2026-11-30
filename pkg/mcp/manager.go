package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/config"
)

// ToolBinding represents one discovered external MCP tool ready to be mounted
// into a ZyHive tool registry under unified Policy, Approval, and Audit.
type ToolBinding struct {
	ServerID    string
	ServerName  string
	OrigName    string
	FullName    string // mcp__<serverId>__<toolName>
	Description string
	InputSchema json.RawMessage
	Invoke      func(ctx context.Context, input json.RawMessage) (string, error)
}

type managedServer struct {
	cfg    config.MCPServerEntry
	client Client
	tools  []Tool
}

// Manager maintains active MCP server connections and their discovered tools.
type Manager struct {
	mu      sync.RWMutex
	servers map[string]*managedServer
}

// NewManager creates an empty MCP manager.
func NewManager() *Manager {
	return &Manager{servers: make(map[string]*managedServer)}
}

// Sync replaces the configured MCP server list, closing removed servers and
// warming tool catalogs for enabled servers in the background.
func (m *Manager) Sync(entries []config.MCPServerEntry) {
	wanted := make(map[string]config.MCPServerEntry, len(entries))
	for _, e := range entries {
		if e.ID != "" && e.Enabled {
			wanted[e.ID] = e
		}
	}

	m.mu.Lock()
	for id, srv := range m.servers {
		if _, ok := wanted[id]; !ok {
			_ = srv.client.Close()
			delete(m.servers, id)
		}
	}
	m.mu.Unlock()

	for _, entry := range wanted {
		e := entry
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := m.ConnectOrRefresh(ctx, e); err != nil {
				log.Printf("[mcp] server %q (%s) init failed: %v", e.Name, e.ID, err)
			}
		}()
	}
}

// ConnectOrRefresh connects to an MCP server, runs the initialize handshake,
// discovers its tool catalog, and stores it in the manager.
func (m *Manager) ConnectOrRefresh(ctx context.Context, entry config.MCPServerEntry) ([]Tool, error) {
	client, err := NewClientFromConfig(entry)
	if err != nil {
		return nil, err
	}
	if _, err := client.Initialize(ctx); err != nil {
		_ = client.Close()
		return nil, err
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		_ = client.Close()
		return nil, err
	}

	m.mu.Lock()
	if prev, ok := m.servers[entry.ID]; ok && prev.client != nil {
		_ = prev.client.Close()
	}
	m.servers[entry.ID] = &managedServer{
		cfg:    entry,
		client: client,
		tools:  tools,
	}
	m.mu.Unlock()
	return tools, nil
}

// Probe performs a one-shot initialize + tools/list check against an MCP server
// without mutating long-lived manager state (used by UI "Test" action).
func Probe(ctx context.Context, entry config.MCPServerEntry) (*InitializeResult, []Tool, error) {
	client, err := NewClientFromConfig(entry)
	if err != nil {
		return nil, nil, err
	}
	defer client.Close()

	initRes, err := client.Initialize(ctx)
	if err != nil {
		return nil, nil, err
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		return initRes, nil, err
	}
	return initRes, tools, nil
}

// ToolBindings returns a point-in-time snapshot of all discovered MCP tools
// across active servers.
func (m *Manager) ToolBindings() []ToolBinding {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out []ToolBinding
	for _, srv := range m.servers {
		serverID := srv.cfg.ID
		serverName := srv.cfg.Name
		if serverName == "" {
			serverName = serverID
		}
		client := srv.client
		for _, t := range srv.tools {
			origName := t.Name
			schema := t.InputSchema
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			desc := t.Description
			if desc == "" {
				desc = fmt.Sprintf("MCP tool %s from %s", origName, serverName)
			} else {
				desc = fmt.Sprintf("[MCP:%s] %s", serverName, desc)
			}
			out = append(out, ToolBinding{
				ServerID:    serverID,
				ServerName:  serverName,
				OrigName:    origName,
				FullName:    NamespacedToolName(serverID, origName),
				Description: desc,
				InputSchema: schema,
				Invoke: func(ctx context.Context, input json.RawMessage) (string, error) {
					res, err := client.CallTool(ctx, origName, input)
					if err != nil {
						return "", err
					}
					formatted := FormatResult(res)
					if res.IsError {
						return "", fmt.Errorf("mcp tool %s error: %s", origName, formatted)
					}
					return formatted, nil
				},
			})
		}
	}
	return out
}

// DiscoveredToolCount returns how many tools are currently cached for serverID.
func (m *Manager) DiscoveredToolCount(serverID string) int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if srv, ok := m.servers[serverID]; ok {
		return len(srv.tools)
	}
	return 0
}

// CloseAll terminates every active MCP server client cleanly.
func (m *Manager) CloseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, srv := range m.servers {
		if srv.client != nil {
			_ = srv.client.Close()
		}
		delete(m.servers, id)
	}
}
