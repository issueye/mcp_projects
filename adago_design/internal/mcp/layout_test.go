package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"adagodesign/internal/canvas"
)

// decodeLayoutOut 把 canvas_layout 的结构化输出还原成强类型结果。
func decodeLayoutOut(t *testing.T, res *CallToolResult) layoutOut {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var out layoutOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal layout out: %v", err)
	}
	return out
}

func TestCanvasLayoutToolSpans(t *testing.T) {
	sess, d := newTestSession(t)
	pid := testProject(t, d)
	seedNode(t, d, canvas.Node{Title: "登录页", Kind: canvas.KindScreen, Width: 393, Height: 852})
	seedNode(t, d, canvas.Node{Title: "设置页", Kind: canvas.KindScreen, Width: 393, Height: 852})
	seedNode(t, d, canvas.Node{Title: "说明", Kind: canvas.KindNote, Width: 600, Height: 320})

	// 多行文本写法：登录页横跨两列，设置页纵跨两行，说明也是两列
	res := callTool(t, sess, "canvas_layout", map[string]any{
		"project":  pid,
		"matrix":   "登录页 登录页 设置页\n说明 说明 设置页",
		"origin_x": 100,
		"origin_y": 50,
	})
	if res.IsError {
		t.Fatalf("canvas_layout 失败: %s", contentText(t, res))
	}
	text := contentText(t, res)
	if !strings.Contains(text, "矩阵 2×3 已排版") {
		t.Fatalf("文本结果缺少矩阵尺寸: %s", text)
	}
	out := decodeLayoutOut(t, res)
	if !out.Applied || out.Moved != 3 || out.Rows != 2 || out.Cols != 3 {
		t.Fatalf("结果异常: applied=%v moved=%d %d×%d", out.Applied, out.Moved, out.Rows, out.Cols)
	}
	if len(out.Cells) != 3 || len(out.Unplaced) != 0 {
		t.Fatalf("cells=%d unplaced=%d，期望 3/0", len(out.Cells), len(out.Unplaced))
	}
	for _, cell := range out.Cells {
		switch cell.Token {
		case "登录页", "说明":
			if cell.ColSpan != 2 || cell.RowSpan != 1 {
				t.Fatalf("%q span = %d×%d，期望 2×1", cell.Token, cell.ColSpan, cell.RowSpan)
			}
		case "设置页":
			if cell.ColSpan != 1 || cell.RowSpan != 2 {
				t.Fatalf("设置页 span = %d×%d，期望 1×2", cell.ColSpan, cell.RowSpan)
			}
		}
	}

	// 画布上的坐标确实落到了矩阵位置（登录页左上角就是原点）
	nodes := d.Store.ListByProject(pid)
	byTitle := map[string]canvas.Node{}
	for _, n := range nodes {
		byTitle[n.Title] = n
	}
	if byTitle["登录页"].X != 100 || byTitle["登录页"].Y != 50 {
		t.Fatalf("登录页 @ (%v,%v)，期望 (100,50)", byTitle["登录页"].X, byTitle["登录页"].Y)
	}
}

func TestCanvasLayoutToolAliasesIndexAndDryRun(t *testing.T) {
	sess, d := newTestSession(t)
	pid := testProject(t, d)
	first := seedNode(t, d, canvas.Node{Title: "卡片 A", Kind: canvas.KindComponent, Width: 420, Height: 320})
	second := seedNode(t, d, canvas.Node{Title: "卡片 B", Kind: canvas.KindComponent, Width: 420, Height: 320})
	third := seedNode(t, d, canvas.Node{Title: "便签", Kind: canvas.KindNote, Width: 300, Height: 200})
	before := d.Store.ListByProject(pid)

	// dry_run：序号 + 别名（1 起序号，按创建顺序），不落库
	res := callTool(t, sess, "canvas_layout", map[string]any{
		"project":  pid,
		"matrix":   [][]string{{"1", "2", "note"}},
		"aliases":  map[string]any{"note": third.ID},
		"dry_run":  true,
		"origin_x": 10,
		"origin_y": 20,
	})
	if res.IsError {
		t.Fatalf("dry_run 失败: %s", contentText(t, res))
	}
	out := decodeLayoutOut(t, res)
	if out.Applied {
		t.Fatal("dry_run 不应 applied")
	}
	if out.Moved != 3 {
		t.Fatalf("dry_run moved=%d，期望 3", out.Moved)
	}
	if out.Cells[0].NodeID != first.ID || out.Cells[1].NodeID != second.ID || out.Cells[2].NodeID != third.ID {
		t.Fatalf("序号/别名解析异常: %+v", out.Cells)
	}
	after := d.Store.ListByProject(pid)
	for i := range before {
		if before[i].ID == after[i].ID && before[i].X != after[i].X {
			t.Fatalf("dry_run 不应改坐标: %s %v → %v", before[i].ID, before[i].X, after[i].X)
		}
	}

	// 去掉 dry_run 再调用一次：同一组坐标应被应用
	res = callTool(t, sess, "canvas_layout", map[string]any{
		"project":  pid,
		"matrix":   [][]string{{"1", "2", "note"}},
		"aliases":  map[string]any{"note": third.ID},
		"origin_x": 10,
		"origin_y": 20,
	})
	if res.IsError {
		t.Fatalf("apply 失败: %s", contentText(t, res))
	}
	got := decodeLayoutOut(t, res)
	if !got.Applied || got.Moved != 3 {
		t.Fatalf("apply 结果异常: applied=%v moved=%d", got.Applied, got.Moved)
	}
	if text := contentText(t, res); !strings.Contains(text, "canvas_undo") {
		t.Fatalf("应用后应提示可撤销: %s", text)
	}

	// 数字格子端到端：二维数组里直接写序号也能用（不必转字符串）
	res = callTool(t, sess, "canvas_layout", map[string]any{
		"project":  pid,
		"matrix":   [][]any{{1, 1, 2}, {3, 3, 2}},
		"dry_run":  true,
		"origin_x": 10,
		"origin_y": 20,
	})
	if res.IsError {
		t.Fatalf("数字矩阵失败: %s", contentText(t, res))
	}
	numOut := decodeLayoutOut(t, res)
	if len(numOut.Cells) != 3 {
		t.Fatalf("数字矩阵 cells = %d，期望 3", len(numOut.Cells))
	}
	for _, cell := range numOut.Cells {
		if cell.Match != "index" {
			t.Fatalf("数字格子应按序号解析: %+v", cell)
		}
	}
	if numOut.Cells[0].NodeID != first.ID || numOut.Cells[1].NodeID != second.ID || numOut.Cells[2].NodeID != third.ID {
		t.Fatalf("数字矩阵序号对应关系异常: %+v", numOut.Cells)
	}
}

func TestCanvasLayoutToolErrors(t *testing.T) {
	sess, d := newTestSession(t)
	pid := testProject(t, d)
	a := seedNode(t, d, canvas.Node{Title: "甲", Kind: canvas.KindNote, Width: 400, Height: 300})
	seedNode(t, d, canvas.Node{Title: "乙", Kind: canvas.KindNote, Width: 400, Height: 300})

	// 对角线重复 token：跨格必须形成矩形
	res := callTool(t, sess, "canvas_layout", map[string]any{
		"project": pid,
		"matrix":  [][]string{{a.ID, "乙"}, {"乙", a.ID}},
	})
	if !res.IsError || !strings.Contains(contentText(t, res), "matrix_span") {
		t.Fatalf("非矩形跨格应返回 matrix_span: %s", contentText(t, res))
	}

	// 未知 token：错误里应列出现有节点，方便自纠
	res = callTool(t, sess, "canvas_layout", map[string]any{
		"project": pid,
		"matrix":  [][]string{{"不存在"}},
	})
	if !res.IsError || !strings.Contains(contentText(t, res), "matrix_ref") {
		t.Fatalf("未知 token 应返回 matrix_ref: %s", contentText(t, res))
	}
	if !strings.Contains(contentText(t, res), a.ID) {
		t.Fatalf("matrix_ref 提示应列出现有节点: %s", contentText(t, res))
	}

	// 同一张稿被两个 token 引用
	res = callTool(t, sess, "canvas_layout", map[string]any{
		"project": pid,
		"matrix":  [][]string{{a.ID, "1"}},
	})
	if !strings.Contains(contentText(t, res), "matrix_duplicate") {
		t.Fatalf("重复节点应返回 matrix_duplicate: %s", contentText(t, res))
	}

	// 空矩阵在进引擎前就被拦下
	res = callTool(t, sess, "canvas_layout", map[string]any{"project": pid})
	if !strings.Contains(contentText(t, res), "matrix_empty") {
		t.Fatalf("空矩阵应返回 matrix_empty: %s", contentText(t, res))
	}
}
