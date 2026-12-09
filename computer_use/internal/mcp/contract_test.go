//go:build windows

package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// TestToolAnnotations 钉 MCP 风险标注表：每个工具都必须有标题与明确语义，
// 只读与破坏性不能同时为真，表里也不能出现工具表之外的名字。
func TestToolAnnotations(t *testing.T) {
	listed := make(map[string]bool, len(toolSpecs()))
	for _, spec := range toolList() {
		listed[spec.Name] = true
		if spec.Annotations == nil {
			t.Fatalf("%s 缺少 MCP annotations", spec.Name)
		}
		if spec.Annotations.Title == "" {
			t.Fatalf("%s 缺少 annotations title", spec.Name)
		}
		if spec.Annotations.ReadOnly && spec.Annotations.Destructive {
			t.Fatalf("%s 不能同时只读和破坏性", spec.Name)
		}
	}
	for name := range toolAnnotations {
		if !listed[name] {
			t.Fatalf("annotations 含有未知工具 %s", name)
		}
	}

	// 观察面：宿主可以自动放行。
	for _, name := range []string{"screen_info", "screenshot", "list_windows", "mask_preview", "list_macros", "macro_script", "wait"} {
		ann, ok := toolAnnotations[name]
		if !ok || !ann.ReadOnly {
			t.Fatalf("%s 应为只读", name)
		}
	}
	// 注入输入或改写用户数据的：宿主应先问一次。
	for _, name := range []string{"click", "drag", "type", "key", "clipboard", "run_script", "run_macro", "delete_macro", "batch"} {
		ann, ok := toolAnnotations[name]
		if !ok || ann.ReadOnly || !ann.Destructive {
			t.Fatalf("%s 应为破坏性写工具", name)
		}
	}
}

// TestAnnotationsReachTheWire 钉住标注真的下发到 tools/list，而不只是留在表里：
// 宿主按 readOnlyHint 自动放行，按 destructiveHint 二次确认。
func TestAnnotationsReachTheWire(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{}`))
	}))
	defer api.Close()

	c := newInProcessClient(t, New(api.URL, "", "test"))
	list, err := c.ListTools(t.Context(), mcpgo.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := map[string]mcpgo.Tool{}
	for _, tool := range list.Tools {
		byName[tool.Name] = tool
	}

	screenshot, ok := byName["screenshot"]
	if !ok {
		t.Fatal("tools/list 缺少 screenshot")
	}
	if screenshot.Annotations.ReadOnlyHint == nil || !*screenshot.Annotations.ReadOnlyHint {
		t.Fatalf("screenshot readOnlyHint = %+v", screenshot.Annotations)
	}
	if screenshot.Annotations.Title != "Screenshot" {
		t.Fatalf("screenshot title = %q", screenshot.Annotations.Title)
	}

	click, ok := byName["click"]
	if !ok {
		t.Fatal("tools/list 缺少 click")
	}
	if click.Annotations.DestructiveHint == nil || !*click.Annotations.DestructiveHint {
		t.Fatalf("click destructiveHint = %+v", click.Annotations)
	}
	if click.Annotations.ReadOnlyHint == nil || *click.Annotations.ReadOnlyHint {
		t.Fatalf("click readOnlyHint = %+v", click.Annotations)
	}
}

// TestErrorCodes 钉住失败映射：模型看到的是稳定 code + hint，而不是同一句
// 未分类的文本。错误码与 browser-use 的 errorResult 同一套形状。
func TestErrorCodes(t *testing.T) {
	t.Run("unreachable", func(t *testing.T) {
		// 127.0.0.1:1 上没有监听者：连不上就是 app.unreachable。
		c := newInProcessClient(t, New("http://127.0.0.1:1", "", "test"))
		req := mcpgo.CallToolRequest{}
		req.Params.Name = "screen_info"
		req.Params.Arguments = map[string]any{}
		res, err := c.CallTool(t.Context(), req)
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		text := res.Content[0].(mcpgo.TextContent).Text
		if !res.IsError || !strings.Contains(text, CodeAppUnreachable) || !strings.Contains(text, "hint: ") {
			t.Fatalf("unreachable 映射不符: %q", text)
		}
	})

	cases := []struct {
		name    string
		status  int
		body    string
		want    string
		wantMsg string
	}{
		{"unauthorized", http.StatusUnauthorized, `{"error":"unauthorized"}`, CodeAppUnauthorized, "unauthorized"},
		{"not found", http.StatusNotFound, `{"error":"no such route"}`, CodeAppNotFound, "no such route"},
		{"conflict", http.StatusConflict, `{"error":"the overlay is off"}`, CodeAppConflict, "the overlay is off"},
		{"failed", http.StatusBadRequest, `{"error":"click: (1,2) is outside the screen"}`, CodeAppFailed, "outside the screen"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer api.Close()

			c := newInProcessClient(t, New(api.URL, "", "test"))
			req := mcpgo.CallToolRequest{}
			req.Params.Name = "screen_info"
			req.Params.Arguments = map[string]any{}
			res, err := c.CallTool(t.Context(), req)
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			text := res.Content[0].(mcpgo.TextContent).Text
			if !res.IsError || !strings.Contains(text, tc.want) {
				t.Fatalf("status %d 映射 = %q，期望 %s", tc.status, text, tc.want)
			}
			// 正文里的 error 字段要保留，模型才知道具体哪里错。
			if !strings.Contains(text, tc.wantMsg) {
				t.Fatalf("status %d 丢了应用错误正文: %q", tc.status, text)
			}
		})
	}

	t.Run("invalid arguments", func(t *testing.T) {
		s := New("http://127.0.0.1:1", "", "test")
		if _, err := s.callTool(t.Context(), "click", []byte(`"not an object"`)); err == nil {
			t.Fatal("非对象参数应报错")
		} else if !strings.Contains(err.Error(), "JSON object") {
			t.Fatalf("参数错误 = %v", err)
		}
	})
}

// TestStructuredContent 钉住结构化输出：JSON 响应同时给文本与 structuredContent，
// 截图除了 image 还带一份坐标；与 browser-use 的结果形状一致。
func TestStructuredContent(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/state":
			w.Write([]byte(`{"screens":[{"index":0,"width":1920}]}`))
		case "/v1/screenshot":
			w.Write([]byte(`{"media_type":"image/png","image_base64":"aGVsbG8=","meta":{"width":10,"height":20}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	c := newInProcessClient(t, New(api.URL, "", "test"))

	req := mcpgo.CallToolRequest{}
	req.Params.Name = "screen_info"
	req.Params.Arguments = map[string]any{}
	res, err := c.CallTool(t.Context(), req)
	if err != nil {
		t.Fatalf("CallTool screen_info: %v", err)
	}
	obj, ok := res.StructuredContent.(map[string]any)
	if !ok || obj["screens"] == nil {
		t.Fatalf("screen_info structuredContent = %#v", res.StructuredContent)
	}

	req = mcpgo.CallToolRequest{}
	req.Params.Name = "screenshot"
	req.Params.Arguments = map[string]any{}
	res, err = c.CallTool(t.Context(), req)
	if err != nil {
		t.Fatalf("CallTool screenshot: %v", err)
	}
	meta, ok := res.StructuredContent.(map[string]any)
	if !ok || meta["width"] != float64(10) || meta["media_type"] != "image/png" {
		t.Fatalf("screenshot structuredContent = %#v", res.StructuredContent)
	}
}
