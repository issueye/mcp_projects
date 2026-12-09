package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHTTPHandler 钉住 MCP 的 HTTP 形状（与 browser-use / computer-use 一致）：
// /mcp 是无状态 Streamable HTTP，/healthz 开放探活；initialize 声明 tools 与
// prompts 两种能力，tools/list 与工具表同源。
func TestHTTPHandler(t *testing.T) {
	d := newTestDeps(t)
	ts := httptest.NewServer(NewHTTPHandler(NewServer(d)))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "mcp-http") {
		t.Fatalf("healthz = %d %q", resp.StatusCode, body)
	}

	post := func(payload string, withVersion bool) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if withVersion {
			req.Header.Set("MCP-Protocol-Version", "2025-03-26")
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /mcp: %v", err)
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		// 通知（没有 id）按协议回 202 且无正文，这里不算错误。
		if strings.TrimSpace(string(raw)) == "" {
			return r.StatusCode, nil
		}
		var msg map[string]any
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("响应不是 JSON-RPC: %v (%s)", err, raw)
		}
		return r.StatusCode, msg
	}

	status, init := post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"check","version":"0"}}}`, false)
	if status != http.StatusOK {
		t.Fatalf("initialize status = %d", status)
	}
	result, _ := init["result"].(map[string]any)
	serverInfo, _ := result["serverInfo"].(map[string]any)
	if serverInfo["name"] != serverName {
		t.Fatalf("serverInfo = %#v", result)
	}
	caps, _ := result["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Fatalf("initialize 应声明 tools 能力: %#v", caps)
	}
	if _, ok := caps["prompts"]; !ok {
		t.Fatalf("initialize 应声明 prompts 能力: %#v", caps)
	}

	status, _ = post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, true)
	if status != http.StatusAccepted && status != http.StatusOK {
		t.Fatalf("initialized status = %d", status)
	}

	status, list := post(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`, true)
	if status != http.StatusOK {
		t.Fatalf("tools/list status = %d", status)
	}
	listResult, _ := list["result"].(map[string]any)
	tools, _ := listResult["tools"].([]any)
	if len(tools) != 36 {
		t.Fatalf("HTTP tools = %d，期望 36", len(tools))
	}

	status, prompts := post(`{"jsonrpc":"2.0","id":3,"method":"prompts/list","params":{}}`, true)
	if status != http.StatusOK {
		t.Fatalf("prompts/list status = %d", status)
	}
	promptResult, _ := prompts["result"].(map[string]any)
	items, _ := promptResult["prompts"].([]any)
	if len(items) != 2 {
		t.Fatalf("HTTP prompts = %d，期望 2", len(items))
	}
}
