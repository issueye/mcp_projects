package gateway

// 本文件覆盖网关的收敛语义（Apply / Stop）与入口防护：
// 串行收敛、成员配置变化重建、Stop 竞态、Host 校验、规范工具名转发。

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"blackbear/internal/model"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// countingClient 给真实客户端包一层，记下 Close 的次数，
// 用来断言"被换下的端点确实把成员连接关了"。
type countingClient struct {
	mcpClient
	closed *atomic.Int32
}

func (c *countingClient) Close() error {
	c.closed.Add(1)
	return c.mcpClient.Close()
}

// dialStats 统计连接器被调用了几次、关掉了几次。
type dialStats struct {
	dialed, closed atomic.Int32
}

// dial 返回一个"每次都新建连接、先耗时 delay"的连接器。耗时用来把
// "正在连成员"这个窗口拉长，方便在窗口里制造并发与 Stop。
func (d *dialStats) dial(t *testing.T, delay time.Duration) dialFunc {
	t.Helper()
	return func(ctx context.Context, srv model.MCPServer) (mcpClient, error) {
		d.dialed.Add(1)
		if delay > 0 {
			time.Sleep(delay)
		}
		_, c := fakeMember(t, srv.ID, "t1")
		return &countingClient{mcpClient: c, closed: &d.closed}, nil
	}
}

// startCountingGateway 起一个成员配置恒为 member 的网关。
func startCountingGateway(t *testing.T, member *model.MCPServer, delay time.Duration) (*Manager, *dialStats) {
	t.Helper()
	stats := &dialStats{}
	mgr := New(0, func(id string) (model.MCPServer, bool) {
		if member != nil {
			return *member, true
		}
		return model.MCPServer{}, false
	})
	mgr.dial = stats.dial(t, delay)
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop() })
	return mgr, stats
}

// TestApplyIsSerialized 两次并发收敛同一个组时只能起一份端点。
// 不串行的话，两边都看到"组没在跑"，各连一遍成员；后写进端点表的那份胜出，
// 先起的那份成员连接（stdio 即子进程）就再也没人关了。
func TestApplyIsSerialized(t *testing.T) {
	mgr, stats := startCountingGateway(t, &model.MCPServer{ID: "x"}, 150*time.Millisecond)
	groups := []model.Group{{ID: "daily", Members: []string{"a", "b", "c"}, Enabled: true}}

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mgr.Apply(groups)
		}()
	}
	wg.Wait()

	if got := stats.dialed.Load(); got != 3 {
		t.Fatalf("3 个成员应只各连一次，实际 dial 了 %d 次（并发收敛重复起了端点）", got)
	}
	if st := mgr.Status(); len(st) != 1 || !st[0].Running || st[0].Tools != 3 {
		t.Fatalf("应只有一个运行中的端点，实际 %+v", st)
	}
	_ = mgr.Stop()
	if closed := stats.closed.Load(); closed != 3 {
		t.Fatalf("Stop 后 3 个成员连接都应被关闭，实际 %d", closed)
	}
}

// TestApplyRestartsWhenMemberConfigChanges 成员 id 没变但配置变了（改了 command / url）
// 也要重建端点，否则端点一直用旧连接，改配置不生效。
func TestApplyRestartsWhenMemberConfigChanges(t *testing.T) {
	member := model.MCPServer{ID: "mem", Transport: model.TransportStdio, Command: "v1"}
	mgr, stats := startCountingGateway(t, &member, 0)
	groups := []model.Group{{ID: "daily", Members: []string{"mem"}, Enabled: true}}

	mgr.Apply(groups)
	mgr.Apply(groups)
	if got := stats.dialed.Load(); got != 1 {
		t.Fatalf("配置没变时不应重连，实际 dial 了 %d 次", got)
	}

	member.Command = "v2"
	mgr.Apply(groups)
	if got := stats.dialed.Load(); got != 2 {
		t.Fatalf("成员配置变了应重建端点，实际 dial 了 %d 次", got)
	}
	if closed := stats.closed.Load(); closed != 1 {
		t.Fatalf("被换下的旧连接应被关闭，实际关闭 %d 个", closed)
	}
	if st := mgr.Status(); len(st) != 1 || !st[0].Running || st[0].ErrText != "" {
		t.Fatalf("重建后端点应正常运行，实际 %+v", st)
	}
}

// TestApplyPicksUpMemberAddedToLibrary 成员一开始不在库里（连不上），之后被导入：
// 配置指纹从"没有"变成"有"，下一次收敛要把端点重建并把它接上。
func TestApplyPicksUpMemberAddedToLibrary(t *testing.T) {
	var member *model.MCPServer // nil 表示"还不在库里"
	stats := &dialStats{}
	mgr := New(0, func(id string) (model.MCPServer, bool) {
		if member == nil {
			return model.MCPServer{}, false
		}
		return *member, true
	})
	mgr.dial = stats.dial(t, 0)
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop() })
	groups := []model.Group{{ID: "daily", Members: []string{"mem"}, Enabled: true}}

	st := mgr.Apply(groups)
	if got := stats.dialed.Load(); got != 0 {
		t.Fatalf("成员不在库里时不应连接，实际 dial 了 %d 次", got)
	}
	if st[0].ErrText != "全部 1 个成员都未连上" {
		t.Fatalf("状态应说明成员都没连上，实际 %+v", st[0])
	}

	member = &model.MCPServer{ID: "mem", Transport: model.TransportStdio, Command: "c"} // 导入进库
	st = mgr.Apply(groups)
	if got := stats.dialed.Load(); got != 1 {
		t.Fatalf("成员入库后应被接上，实际 dial 了 %d 次", got)
	}
	if !st[0].Running || st[0].Tools != 1 || st[0].ErrText != "" {
		t.Fatalf("成员接上后端点应正常，实际 %+v", st[0])
	}
}

// TestStopDuringApplyClosesLateEndpoint 连接成员的途中网关被 Stop：迟到的端点必须被关掉，
// 而不是存进一张已经没人服务的表里（成员进程会一直挂到管理台退出）。
func TestStopDuringApplyClosesLateEndpoint(t *testing.T) {
	mgr, stats := startCountingGateway(t, &model.MCPServer{ID: "x"}, 300*time.Millisecond)
	groups := []model.Group{{ID: "daily", Members: []string{"a", "b"}, Enabled: true}}

	done := make(chan struct{})
	go func() {
		defer close(done)
		mgr.Apply(groups)
	}()
	time.Sleep(50 * time.Millisecond) // 等 Apply 走到"正在连成员"
	_ = mgr.Stop()
	<-done

	if dialed, closed := stats.dialed.Load(), stats.closed.Load(); dialed == 0 || closed != dialed {
		t.Fatalf("迟到的端点应连同成员连接一起关掉，实际 dial %d / close %d", dialed, closed)
	}
	mgr.mu.Lock()
	left := len(mgr.sets)
	mgr.mu.Unlock()
	if left != 0 {
		t.Fatalf("Stop 之后端点表应清空，实际还剩 %d 个", left)
	}
}

// TestApplyWhenNotListeningDoesNothing 网关没在监听时（Start 之前、Stop 之后），
// 收敛只汇报未运行，不起任何端点。
func TestApplyWhenNotListeningDoesNothing(t *testing.T) {
	stats := &dialStats{}
	mgr := New(0, func(id string) (model.MCPServer, bool) {
		return model.MCPServer{ID: id}, true
	})
	mgr.dial = stats.dial(t, 0)
	groups := []model.Group{{ID: "daily", Members: []string{"a"}, Enabled: true}}

	assertNotRunning := func(step string) {
		t.Helper()
		st := mgr.Apply(groups)
		if len(st) != 1 || st[0].Running {
			t.Fatalf("%s：Apply 不应起端点，实际 %+v", step, st)
		}
	}

	assertNotRunning("Start 之前")
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := mgr.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	assertNotRunning("Stop 之后")

	if got := stats.dialed.Load(); got != 0 {
		t.Fatalf("没在监听时不应连接任何成员，实际 dial 了 %d 次", got)
	}
}

// TestGatewayRejectsNonLocalHost Host 不是回环地址的请求一律 403（DNS rebinding 防护）。
func TestGatewayRejectsNonLocalHost(t *testing.T) {
	_, c1 := fakeMember(t, "mem-go", "search")
	mgr := startTestGateway(t, map[string]mcpClient{"mem-go": c1},
		model.Group{ID: "daily", Members: []string{"mem-go"}, Enabled: true})

	post := func(host string) (int, string) {
		t.Helper()
		body := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		req, err := http.NewRequest(http.MethodPost, mgr.EndpointURL("daily"), body)
		if err != nil {
			t.Fatalf("构造请求: %v", err)
		}
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("请求 Host=%q: %v", host, err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}

	for _, host := range []string{"evil.example:8790", "127.0.0.1.evil.example", "localhost.evil.example", "[::ffff:127.0.0.1]:8790"} {
		code, body := post(host)
		if code != http.StatusForbidden || !strings.Contains(body, CodeHostForbidden) {
			t.Errorf("Host=%q 应被 403（%s）拒绝，实际 %d: %s", host, CodeHostForbidden, code, body)
		}
	}
	for _, host := range []string{"127.0.0.1", "localhost", "LOCALHOST:8790", "[::1]:8790"} {
		code, body := post(host)
		if code == http.StatusForbidden {
			t.Errorf("Host=%q 是回环地址，不应被拒绝: %s", host, body)
		}
	}
}

// TestLocalHost 覆盖 Host 判定的边界。空串走 HTTP 层发不出来（客户端会回落到
// URL 里的主机），所以在这里单独验：认不出的一律拒绝。
func TestLocalHost(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1":               true,
		"127.0.0.1:8790":          true,
		"localhost":               true,
		"LOCALHOST:8790":          true,
		"[::1]:8790":              true,
		"::1":                     true,
		"":                        false,
		"evil.example:8790":       false,
		"127.0.0.1.evil.example":  false,
		"localhost.evil.example":  false,
		"[::ffff:127.0.0.1]:8790": false,
		"0.0.0.0:8790":            false,
	}
	for host, want := range cases {
		if got := localHost(host); got != want {
			t.Errorf("localHost(%q) = %v, 期望 %v", host, got, want)
		}
	}
}

// TestToolCallForwardsCanonicalToolName 工具名的查找不分大小写，但转发给成员的必须是
// 成员自己报的规范名：成员通常区分大小写，原样转发只会换来一句 unknown tool。
func TestToolCallForwardsCanonicalToolName(t *testing.T) {
	_, c1 := fakeMember(t, "mem-go", "search")
	mgr := startTestGateway(t, map[string]mcpClient{"mem-go": c1},
		model.Group{ID: "daily", Members: []string{"mem-go"}, Enabled: true})
	c, ctx, cancel := connectStreamable(t, mgr.EndpointURL("daily"))
	defer cancel()
	defer c.Close()

	for _, asked := range []string{"search", "SEARCH", "Search"} {
		res, err := c.CallTool(ctx, mcpgo.CallToolRequest{Params: mcpgo.CallToolParams{
			Name: ToolCallName, Arguments: map[string]any{"server": "mem-go", "tool": asked},
		}})
		if err != nil {
			t.Fatalf("tool=%q: %v", asked, err)
		}
		if txt := textOf(res); txt != "search:search" {
			t.Fatalf("tool=%q 应按规范名 search 转发，成员实际收到 %q", asked, txt)
		}
	}
}
