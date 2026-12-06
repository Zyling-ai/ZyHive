// pkg/tools/connector_tool.go — mounts zero-code enterprise HTTP business connectors
// (ERP / CRM / OA / internal KB APIs) as governed `biz__<id>` tools.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/netguard"
)

const maxConnectorResponseBytes = 256 * 1024 // 256 KiB cap

var safeConnectorNameRe = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

// ConnectorToolName returns the canonical governed tool name (`biz__<id>`)
// for an enterprise HTTP business connector.
func ConnectorToolName(id string) string {
	clean := strings.Trim(safeConnectorNameRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(id)), "_"), "_")
	if clean == "" {
		clean = "api"
	}
	return "biz__" + clean
}

// WithEnterpriseConnectors registers every enabled EnterpriseConnectorEntry
// as a `biz__<id>` tool in the registry. Must be called BEFORE ConfigureGovernance
// so all business API calls obey ToolPolicy (including group:biz), ApprovalBroker,
// and ToolAudit.
func (r *Registry) WithEnterpriseConnectors(connectors []config.EnterpriseConnectorEntry) {
	if len(connectors) == 0 {
		return
	}
	for _, entry := range connectors {
		if !entry.Enabled || strings.TrimSpace(entry.URL) == "" {
			continue
		}
		c := entry // capture value copy
		toolName := ConnectorToolName(c.ID)

		props := make(map[string]any, len(c.Params))
		required := make([]string, 0, len(c.Params))
		for _, p := range c.Params {
			pName := strings.TrimSpace(p.Name)
			if pName == "" {
				continue
			}
			pType := strings.TrimSpace(p.Type)
			if pType == "" {
				pType = "string"
			}
			props[pName] = map[string]any{
				"type":        pType,
				"description": p.Description,
			}
			if p.Required {
				required = append(required, pName)
			}
		}
		schemaObj := map[string]any{
			"type":       "object",
			"properties": props,
		}
		if len(required) > 0 {
			schemaObj["required"] = required
		}
		schemaRaw, _ := json.Marshal(schemaObj)

		desc := strings.TrimSpace(c.Description)
		if desc == "" {
			desc = fmt.Sprintf("调用企业业务系统接口「%s」(%s)", c.Name, strings.ToUpper(c.Method))
		} else {
			desc = fmt.Sprintf("[企业系统:%s] %s", c.Name, desc)
		}
		if c.ReadOnly {
			desc += "（只读查询）"
		}

		def := llm.ToolDef{
			Name:        toolName,
			Description: desc,
			InputSchema: schemaRaw,
		}
		r.register(def, func(ctx context.Context, input json.RawMessage) (string, error) {
			return ExecuteEnterpriseConnector(ctx, c, input)
		})
	}
}

// ExecuteEnterpriseConnector executes one EnterpriseConnectorEntry with the given
// JSON arguments and returns a concise, size-capped response string.
func ExecuteEnterpriseConnector(ctx context.Context, c config.EnterpriseConnectorEntry, rawInput json.RawMessage) (string, error) {
	args := map[string]any{}
	if len(bytes.TrimSpace(rawInput)) > 0 {
		if err := json.Unmarshal(rawInput, &args); err != nil {
			return "", fmt.Errorf("invalid connector arguments: %w", err)
		}
	}
	for _, p := range c.Params {
		if p.Required {
			v, ok := args[p.Name]
			if !ok || v == nil || strings.TrimSpace(fmt.Sprint(v)) == "" {
				return "", fmt.Errorf("缺少必填参数: %s", p.Name)
			}
		}
	}

	targetURL, err := interpolateConnectorURL(c.URL, args)
	if err != nil {
		return "", err
	}

	method := strings.ToUpper(strings.TrimSpace(c.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	if method != http.MethodGet && method != http.MethodHead {
		if strings.TrimSpace(c.BodyTemplate) != "" {
			rendered := interpolateBodyTemplate(c.BodyTemplate, args)
			bodyReader = strings.NewReader(rendered)
		} else if len(args) > 0 {
			raw, _ := json.Marshal(args)
			bodyReader = bytes.NewReader(raw)
		}
	}

	timeout := time.Duration(c.TimeoutSec) * time.Second
	if timeout <= 0 || timeout > 120*time.Second {
		timeout = 15 * time.Second
	}

	var client *http.Client
	if c.AllowPrivateNetwork {
		// Explicit enterprise intranet/LAN opt-in (e.g. internal ERP/OA server).
		client = &http.Client{Timeout: timeout}
	} else {
		if err := netguard.ValidateURL(ctx, targetURL); err != nil {
			return "", fmt.Errorf("企业接口地址被安全策略拦截（若为公司内网地址请开启「允许内网访问」）: %w", err)
		}
		client = netguard.NewSafeClient(timeout)
	}

	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return "", fmt.Errorf("build connector request: %w", err)
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.5")
	for k, v := range c.Headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("调用企业接口失败: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取企业接口响应失败: %w", err)
	}
	truncated := len(bodyBytes) > maxConnectorResponseBytes
	if truncated {
		bodyBytes = bodyBytes[:maxConnectorResponseBytes]
	}

	text := strings.TrimSpace(string(bodyBytes))
	if truncated {
		text += "\n…(响应已截断，超过 256 KiB)"
	}
	if resp.StatusCode >= 400 {
		return text, fmt.Errorf("企业接口返回 HTTP %d", resp.StatusCode)
	}
	if text == "" {
		return fmt.Sprintf("HTTP %d (空响应)", resp.StatusCode), nil
	}
	return text, nil
}

func interpolateConnectorURL(rawURL string, args map[string]any) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("无效的接口 URL: %q（仅支持 http/https）", rawURL)
	}

	out := rawURL
	qIdx := strings.Index(out, "?")
	pathPart := out
	queryPart := ""
	if qIdx >= 0 {
		pathPart = out[:qIdx]
		queryPart = out[qIdx:]
	}

	for k, v := range args {
		placeholder := "{{" + k + "}}"
		strVal := fmt.Sprint(v)
		pathPart = strings.ReplaceAll(pathPart, placeholder, url.PathEscape(strVal))
		queryPart = strings.ReplaceAll(queryPart, placeholder, url.QueryEscape(strVal))
	}
	result := pathPart + queryPart
	if strings.Contains(result, "{{") && strings.Contains(result, "}}") {
		return "", fmt.Errorf("接口 URL 中仍有未填充参数占位符: %s", result)
	}
	return result, nil
}

func interpolateBodyTemplate(tpl string, args map[string]any) string {
	out := tpl
	for k, v := range args {
		placeholder := "{{" + k + "}}"
		if !strings.Contains(out, placeholder) {
			continue
		}
		// Safely JSON-encode string values without outer quotes when inside quotes,
		// or full JSON value when used bare.
		raw, err := json.Marshal(v)
		if err != nil {
			continue
		}
		if s, ok := v.(string); ok {
			// Escape inner JSON string content cleanly
			inner := string(raw)
			if len(inner) >= 2 && inner[0] == '"' && inner[len(inner)-1] == '"' {
				inner = inner[1 : len(inner)-1]
			}
			// Replace quoted "{{k}}" first, then bare {{k}}
			out = strings.ReplaceAll(out, `"`+placeholder+`"`, `"`+inner+`"`)
			out = strings.ReplaceAll(out, placeholder, s)
		} else {
			out = strings.ReplaceAll(out, placeholder, string(raw))
		}
	}
	return out
}
