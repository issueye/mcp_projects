package canvas

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// ---------- 矩阵解析 ----------

func TestParseMatrixText(t *testing.T) {
	cases := []struct {
		name string
		text string
		want [][]string
	}{
		{"换行分行 + 空白分列", "a a b\nc c b", [][]string{{"a", "a", "b"}, {"c", "c", "b"}}},
		{"竖线分列", "a|a|b\nc|c|b", [][]string{{"a", "a", "b"}, {"c", "c", "b"}}},
		{"引号里的空格与竖线保持", `"登录 页" b|"详情|页"`, [][]string{{"登录 页", "b", "详情|页"}}},
		{"空行忽略 + 短行不补齐", "a b\n\nc", [][]string{{"a", "b"}, {"c"}}},
		{"双竖线保留空单元格", "a||b", [][]string{{"a", "", "b"}}},
		{"行尾竖线保留空单元格", "a|", [][]string{{"a", ""}}},
		{"全角引号当直引号", "“登录 页” b", [][]string{{"登录 页", "b"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseMatrixText(tc.text)
			if err != nil {
				t.Fatalf("ParseMatrixText(%q): %v", tc.text, err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("行数 = %d，期望 %d（%q）", len(got), len(tc.want), tc.text)
			}
			for r := range tc.want {
				if len(got[r]) != len(tc.want[r]) {
					t.Fatalf("第 %d 行列数 = %d，期望 %d（%q）", r+1, len(got[r]), len(tc.want[r]), tc.text)
				}
				for c := range tc.want[r] {
					if got[r][c] != tc.want[r][c] {
						t.Fatalf("第 %d 行第 %d 列 = %q，期望 %q", r+1, c+1, got[r][c], tc.want[r][c])
					}
				}
			}
		})
	}
}

func TestParseMatrixTextErrors(t *testing.T) {
	if _, err := ParseMatrixText("  \n\n"); !errors.Is(err, ErrMatrixEmpty) {
		t.Fatalf("全空文本应返回 ErrMatrixEmpty，得到 %v", err)
	}
	if _, err := ParseMatrixText(`a "b c`); !errors.Is(err, ErrMatrixParse) {
		t.Fatalf("未闭合引号应返回 ErrMatrixParse，得到 %v", err)
	}
}

func TestMatrixUnmarshalJSON(t *testing.T) {
	// 三种写法都要落到同一张矩阵
	var nested Matrix
	if err := json.Unmarshal([]byte(`[["a","a","b"],["c","c","b"]]`), &nested); err != nil {
		t.Fatalf("二维数组: %v", err)
	}
	var rows Matrix
	if err := json.Unmarshal([]byte(`["a a b","c c b"]`), &rows); err != nil {
		t.Fatalf("行字符串数组: %v", err)
	}
	var text Matrix
	if err := json.Unmarshal([]byte(`"a a b\nc c b"`), &text); err != nil {
		t.Fatalf("多行文本: %v", err)
	}
	// 数字格子直接按序号用：1 / 1.0 都要归一到 "1"，null 当空位
	var numeric Matrix
	if err := json.Unmarshal([]byte(`[[1,1.0,2],[3,null,2]]`), &numeric); err != nil {
		t.Fatalf("数字矩阵: %v", err)
	}
	if numeric[0][2] != "2" || numeric[1][1] != "" || numeric[0][1] != "1" {
		t.Fatalf("数字矩阵归一化异常: %v", numeric)
	}
	// 一维数字数组 = 单行矩阵
	var rowOfNumbers Matrix
	if err := json.Unmarshal([]byte(`[1,2,0]`), &rowOfNumbers); err != nil {
		t.Fatalf("单行数字矩阵: %v", err)
	}
	if len(rowOfNumbers) != 1 || rowOfNumbers[0][2] != "0" {
		t.Fatalf("单行数字矩阵异常: %v", rowOfNumbers)
	}
	want := [][]string{{"a", "a", "b"}, {"c", "c", "b"}}
	for name, got := range map[string]Matrix{"nested": nested, "rows": rows, "text": text} {
		if len(got) != len(want) {
			t.Fatalf("%s 行数 = %d，期望 %d", name, len(got), len(want))
		}
		for r := range want {
			for c := range want[r] {
				if got[r][c] != want[r][c] {
					t.Fatalf("%s(%d,%d) = %q，期望 %q", name, r, c, got[r][c], want[r][c])
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(`123`), &text); !errors.Is(err, ErrMatrixParse) {
		t.Fatalf("非矩阵 JSON 应返回 ErrMatrixParse，得到 %v", err)
	}
}

// ---------- 排版引擎 ----------

// addSizedNode 是带明确宽高的节点（矩阵排版按真实尺寸推导网格）。
func addSizedNode(t *testing.T, s *Store, projectID, title string, w, h int) Node {
	t.Helper()
	return addNode(t, s, projectID, Node{Title: title, Kind: KindNote, Width: w, Height: h})
}

func nodesByTitle(t *testing.T, s *Store) map[string]Node {
	t.Helper()
	out := map[string]Node{}
	for _, n := range s.List() {
		out[n.Title] = n
	}
	return out
}

func fptr(v float64) *float64 { return &v }

// errorCode 从 doJSON 解码后的响应体里取稳定错误码（doJSON 已关闭 body）。
func errorCode(body map[string]any) string {
	e, ok := body["error"].(map[string]any)
	if !ok {
		return ""
	}
	code, _ := e["code"].(string)
	return code
}

func TestApplyGridLayoutSpans(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "a", 393, 852)
	addSizedNode(t, s, pid, "b", 393, 852)
	addSizedNode(t, s, pid, "c", 600, 320)

	res, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"a", "a", "c"}, {"b", "b", "c"}},
		OriginX: fptr(100), OriginY: fptr(50),
	})
	if err != nil {
		t.Fatalf("ApplyGridLayout: %v", err)
	}
	if !res.Applied || res.Moved != 3 {
		t.Fatalf("applied=%v moved=%d，期望 true/3", res.Applied, res.Moved)
	}
	if res.Rows != 2 || res.Cols != 3 {
		t.Fatalf("矩阵尺寸 = %d×%d，期望 2×3", res.Rows, res.Cols)
	}
	if len(res.Cells) != 3 {
		t.Fatalf("cells = %d，期望 3", len(res.Cells))
	}
	// 跨格：a/b 横跨 2 列，c 纵跨 2 行
	for _, cell := range res.Cells {
		switch cell.Token {
		case "a", "b":
			if cell.ColSpan != 2 || cell.RowSpan != 1 {
				t.Fatalf("%s span = %d×%d，期望 2×1", cell.Token, cell.ColSpan, cell.RowSpan)
			}
		case "c":
			if cell.ColSpan != 1 || cell.RowSpan != 2 {
				t.Fatalf("c span = %d×%d，期望 1×2", cell.ColSpan, cell.RowSpan)
			}
		}
	}
	got := nodesByTitle(t, s)
	if got["a"].X != 100 || got["a"].Y != 50 {
		t.Fatalf("a @ (%v,%v)，期望 (100,50)", got["a"].X, got["a"].Y)
	}
	// 列 0/1 各 172.5 宽：跨两列刚好容下 393（172.5*2+48）
	if got["b"].X != 100 || got["b"].Y != 950 {
		t.Fatalf("b @ (%v,%v)，期望 (100,950)", got["b"].X, got["b"].Y)
	}
	if got["c"].X != 541 {
		t.Fatalf("c.x = %v，期望 541", got["c"].X)
	}
}

func TestApplyGridLayoutAlignCenter(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "wide", 400, 300)
	addSizedNode(t, s, pid, "tall", 200, 400)

	res, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"wide", "tall"}},
		Align:   "center",
		OriginX: fptr(0), OriginY: fptr(0),
	})
	if err != nil {
		t.Fatalf("ApplyGridLayout: %v", err)
	}
	got := nodesByTitle(t, s)
	// 行高取 400：wide 垂直居中多出 100 → y=100；tall 撑满行高 → y=0
	if got["wide"].Y != 50 || got["tall"].Y != 0 {
		t.Fatalf("center 对齐 y = %v/%v，期望 50/0", got["wide"].Y, got["tall"].Y)
	}
	if res.Cells[0].X != 0 || res.Cells[1].X != 448 {
		t.Fatalf("center 对齐 x = %v/%v，期望 0/448", res.Cells[0].X, res.Cells[1].X)
	}
}

func TestApplyGridLayoutReferences(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	a := addSizedNode(t, s, pid, "登录页 · element", 400, 300)
	b := addSizedNode(t, s, pid, "设置页", 400, 300)
	c := addSizedNode(t, s, pid, "帮助说明", 200, 120)
	d := addSizedNode(t, s, pid, "别名叫", 300, 200)

	// 序号（1-based）、精确标题、模糊标题、别名四种引用各来一次
	res, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"1", "设置页", "帮助", "note"}},
		Aliases: map[string]string{"note": d.ID},
		OriginX: fptr(0), OriginY: fptr(0),
	})
	if err != nil {
		t.Fatalf("ApplyGridLayout: %v", err)
	}
	matches := map[string]string{}
	for _, cell := range res.Cells {
		matches[cell.Token] = cell.Match
	}
	if matches["1"] != "index" || matches["设置页"] != "title" || matches["帮助"] != "title_partial" || matches["note"] != "alias" {
		t.Fatalf("match 方式 = %v", matches)
	}
	if res.Cells[0].NodeID != a.ID || res.Cells[1].NodeID != b.ID ||
		res.Cells[2].NodeID != c.ID || res.Cells[3].NodeID != d.ID {
		t.Fatalf("引用解析结果不对: %+v", res.Cells)
	}
	// 模糊匹配要给一条警告，方便 Agent 核对
	found := false
	for _, w := range res.Warnings {
		if w != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("模糊标题应带 warning: %+v", res.Warnings)
	}
}

func TestApplyGridLayoutDuplicateNodeRejected(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	a := addSizedNode(t, s, pid, "a", 400, 300)
	addSizedNode(t, s, pid, "b", 400, 300)
	_, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{a.ID, "1"}},
		Aliases: nil,
	})
	if !errors.Is(err, ErrMatrixDuplicateNode) {
		t.Fatalf("同一节点两个 token 应报 ErrMatrixDuplicateNode，得到 %v", err)
	}
}

func TestApplyGridLayoutAmbiguousTitle(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "首页", 400, 300)
	addSizedNode(t, s, pid, "首页", 400, 300)
	_, err := s.ApplyGridLayout(pid, GridLayoutSpec{Matrix: Matrix{{"首页"}}})
	if !errors.Is(err, ErrMatrixAmbiguous) {
		t.Fatalf("重名标题应报 ErrMatrixAmbiguous，得到 %v", err)
	}
}

func TestApplyGridLayoutUnknownToken(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "a", 400, 300)
	if _, err := s.ApplyGridLayout(pid, GridLayoutSpec{Matrix: Matrix{{"nope"}}}); !errors.Is(err, ErrMatrixRef) {
		t.Fatalf("未知 token 应报 ErrMatrixRef，得到 %v", err)
	}
	if _, err := s.ApplyGridLayout(pid, GridLayoutSpec{Matrix: Matrix{{"9"}}}); !errors.Is(err, ErrMatrixRef) {
		t.Fatalf("越界序号应报 ErrMatrixRef，得到 %v", err)
	}
}

func TestApplyGridLayoutSpanMustBeRectangle(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "a", 400, 300)
	addSizedNode(t, s, pid, "b", 400, 300)
	_, err := s.ApplyGridLayout(pid, GridLayoutSpec{Matrix: Matrix{{"a", "b"}, {"b", "a"}}})
	if !errors.Is(err, ErrMatrixSpan) {
		t.Fatalf("对角线重复 token 应报 ErrMatrixSpan，得到 %v", err)
	}
}

func TestApplyGridLayoutEmptyCellSpacing(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	a := addSizedNode(t, s, pid, "a", 100, 50)
	addSizedNode(t, s, pid, "b", 100, 50)
	_, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"a", "0", "b"}},
		OriginX: fptr(0), OriginY: fptr(0),
	})
	if err != nil {
		t.Fatalf("ApplyGridLayout: %v", err)
	}
	got := nodesByTitle(t, s)
	// 空列宽 0，所以 b.x = a.width + 2*gap
	if want := float64(a.Width) + 2*matrixDefaultGap; got["b"].X != want {
		t.Fatalf("b.x = %v，期望 %v（空列也占一个格子间距）", got["b"].X, want)
	}
}

func TestApplyGridLayoutDryRunAndUndo(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "a", 400, 300)
	addSizedNode(t, s, pid, "b", 400, 300)
	addSizedNode(t, s, pid, "c", 400, 300)
	before := nodesByTitle(t, s)
	depthBefore, _ := s.HistoryDepth()

	res, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"a", "b", "c"}},
		OriginX: fptr(500), OriginY: fptr(400), DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry_run: %v", err)
	}
	if res.Applied {
		t.Fatal("dry_run 不应标记 applied")
	}
	if res.Moved != 3 {
		t.Fatalf("dry_run moved = %d，期望 3", res.Moved)
	}
	if res.Cells[0].X != 500 || res.Cells[0].Y != 400 {
		t.Fatalf("dry_run 坐标 = %v,%v，期望 500,400", res.Cells[0].X, res.Cells[0].Y)
	}
	if undo, _ := s.HistoryDepth(); undo != depthBefore {
		t.Fatalf("dry_run 不应写历史：%d → %d", depthBefore, undo)
	}
	if got := nodesByTitle(t, s); got["a"].X != before["a"].X || got["b"].X != before["b"].X {
		t.Fatalf("dry_run 不应改坐标: before a.x=%v now %v", before["a"].X, got["a"].X)
	}

	// 真正落库后：一条撤销记录就能整体回退
	if _, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"a", "b", "c"}},
		OriginX: fptr(500), OriginY: fptr(400),
	}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if undo, _ := s.HistoryDepth(); undo != depthBefore+1 {
		t.Fatalf("一次矩阵排版应只压一条历史：%d → %d", depthBefore, undo)
	}
	if _, ok := s.Undo(); !ok {
		t.Fatal("矩阵排版应可撤销")
	}
	if got := nodesByTitle(t, s); got["a"].X != before["a"].X || got["a"].Y != before["a"].Y {
		t.Fatalf("撤销后 a @ (%v,%v)，期望 (%v,%v)", got["a"].X, got["a"].Y, before["a"].X, before["a"].Y)
	}
}

func TestApplyGridLayoutIdempotent(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "a", 400, 300)
	addSizedNode(t, s, pid, "b", 400, 300)
	spec := GridLayoutSpec{Matrix: Matrix{{"a", "b"}}, OriginX: fptr(120), OriginY: fptr(90)}
	if _, err := s.ApplyGridLayout(pid, spec); err != nil {
		t.Fatalf("first: %v", err)
	}
	depth, _ := s.HistoryDepth()
	res, err := s.ApplyGridLayout(pid, spec)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if res.Moved != 0 || res.Applied {
		t.Fatalf("二次排版 moved=%d applied=%v，期望 0/false", res.Moved, res.Applied)
	}
	if undo2, _ := s.HistoryDepth(); undo2 != depth {
		t.Fatalf("幂等调用不应写历史：%d → %d", depth, undo2)
	}
}

func TestApplyGridLayoutProjectInference(t *testing.T) {
	s, _ := OpenStore("")
	p1, _ := s.AddProject("项目一", "")
	p2, _ := s.AddProject("项目二", "")
	addSizedNode(t, s, p1.ID, "a", 400, 300)

	// 只有一个项目有节点：留空 project 可以推断
	res, err := s.ApplyGridLayout("", GridLayoutSpec{Matrix: Matrix{{"a"}}})
	if err != nil {
		t.Fatalf("单项目推断失败: %v", err)
	}
	if res.Project != p1.ID {
		t.Fatalf("推断项目 = %q，期望 %q", res.Project, p1.ID)
	}

	// 两个项目都有节点：必须显式指定，避免跨画布排版
	addSizedNode(t, s, p2.ID, "b", 400, 300)
	if _, err := s.ApplyGridLayout("", GridLayoutSpec{Matrix: Matrix{{"a"}}}); !errors.Is(err, ErrMatrixProjectRequired) {
		t.Fatalf("跨项目留空应报 ErrMatrixProjectRequired，得到 %v", err)
	}
	// 指定项目后，另一项目的同名 token 不会被误排
	if _, err := s.ApplyGridLayout(p2.ID, GridLayoutSpec{Matrix: Matrix{{"a"}}}); !errors.Is(err, ErrMatrixRef) {
		t.Fatalf("跨项目引用应报 ErrMatrixRef，得到 %v", err)
	}
}

func TestApplyGridLayoutRefitsFrame(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	a := addNode(t, s, pid, Node{Title: "a", Kind: KindNote, X: 80, Y: 80, Width: 393, Height: 852})
	b := addNode(t, s, pid, Node{Title: "b", Kind: KindNote, X: 521, Y: 80, Width: 393, Height: 852})
	// 与 groupTool 的算法一致：成员包围盒外扩 28，底部再留 24 给标题
	frame := addNode(t, s, pid, Node{
		Title: "分组", Kind: KindFrame, X: 52, Y: 52, Width: 890, Height: 932,
		Tags: []string{"frame", "project:" + pid, a.ID, b.ID},
	})

	res, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"a"}, {"b"}},
		OriginX: fptr(100), OriginY: fptr(60),
	})
	if err != nil {
		t.Fatalf("ApplyGridLayout: %v", err)
	}
	if len(res.Frames) != 1 || res.Frames[0].NodeID != frame.ID {
		t.Fatalf("分组框应被重算: %+v", res.Frames)
	}
	if res.Frames[0].Members != 2 {
		t.Fatalf("分组框成员数 = %d，期望 2", res.Frames[0].Members)
	}
	got, err := s.Get(frame.ID)
	if err != nil {
		t.Fatal(err)
	}
	// members: a(100,60,393×852), b(100,960,393×852)；原外扩量 28/28/28/52
	if got.X != 72 || got.Y != 32 {
		t.Fatalf("分组框 @ (%v,%v)，期望 (72,32)", got.X, got.Y)
	}
	if got.Width != 449 || got.Height != 1832 {
		t.Fatalf("分组框尺寸 = %d×%d，期望 449×1832", got.Width, got.Height)
	}
	// 退一步：撤销同时还原成员与分组框
	if _, ok := s.Undo(); !ok {
		t.Fatal("矩阵排版应可撤销")
	}
	restored, _ := s.Get(frame.ID)
	if restored.Width != 890 || restored.Height != 932 {
		t.Fatalf("撤销后分组框 = %d×%d，期望 890×932", restored.Width, restored.Height)
	}
}

func TestApplyGridLayoutOverlapWarning(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "a", 400, 300)
	addSizedNode(t, s, pid, "b", 400, 300)
	addSizedNode(t, s, pid, "c", 400, 300) // 未被引用：自动排在 b 右侧
	if _, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"a", "b"}},
		OriginX: fptr(900), OriginY: fptr(80),
	}); err != nil {
		t.Fatalf("ApplyGridLayout: %v", err)
	}
	// a 落到 900..1300，而 c 还在 976（自动排版位置）→ 应提示重叠
	res, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix:  Matrix{{"a", "b"}},
		OriginX: fptr(900), OriginY: fptr(80), DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry_run: %v", err)
	}
	warned := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "重叠") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("未引用节点与新落点重叠时应给 warning: %+v", res.Warnings)
	}
}

func TestApplyGridLayoutNoFramesWhenDisableRefit(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	a := addSizedNode(t, s, pid, "a", 400, 300)
	f := addNode(t, s, pid, Node{
		Title: "分组", Kind: KindFrame, X: 0, Y: 0, Width: 1000, Height: 1000,
		Tags: []string{"frame", "project:" + pid, a.ID},
	})
	no := false
	_, err := s.ApplyGridLayout(pid, GridLayoutSpec{
		Matrix: Matrix{{"a"}}, RefitFrames: &no,
	})
	if err != nil {
		t.Fatalf("ApplyGridLayout: %v", err)
	}
	got, _ := s.Get(f.ID)
	if got.X != 0 || got.Y != 0 {
		t.Fatalf("refit_frames=false 时不应移动分组框，得到 (%v,%v)", got.X, got.Y)
	}
}

func TestApplyGridLayoutBadSpec(t *testing.T) {
	s, _ := OpenStore("")
	pid := newTestProject(t, s)
	addSizedNode(t, s, pid, "a", 400, 300)
	if _, err := s.ApplyGridLayout(pid, GridLayoutSpec{Matrix: Matrix{{"a"}}, Align: "diagonal"}); !errors.Is(err, ErrMatrixBadSpec) {
		t.Fatalf("非法 align 应报 ErrMatrixBadSpec，得到 %v", err)
	}
	if _, err := s.ApplyGridLayout(pid, GridLayoutSpec{Matrix: Matrix{{"a"}}, Gap: fptr(-1)}); !errors.Is(err, ErrMatrixBadSpec) {
		t.Fatalf("负 gap 应报 ErrMatrixBadSpec，得到 %v", err)
	}
	if _, err := s.ApplyGridLayout(pid, GridLayoutSpec{Matrix: Matrix{}}); !errors.Is(err, ErrMatrixEmpty) {
		t.Fatalf("空矩阵应报 ErrMatrixEmpty，得到 %v", err)
	}
}

func TestHTTPLayoutEndpoint(t *testing.T) {
	srv, ts := newTestServer(t)
	p, err := srv.store.AddProject("矩阵排版", "")
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	addNode(t, srv.store, p.ID, Node{Title: "a", Kind: KindNote, Width: 400, Height: 300})
	addNode(t, srv.store, p.ID, Node{Title: "b", Kind: KindNote, Width: 400, Height: 300})

	res, body := doJSON(t, "POST", ts.URL+"/api/layout", map[string]any{
		"project": p.ID,
		// 行文本写法由 Matrix 的 UnmarshalJSON 承接，HTTP 面同样可用
		"matrix":   "a\nb",
		"origin_x": 40,
		"origin_y": 60,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/layout = %d", res.StatusCode)
	}
	if body["applied"] != true {
		t.Fatalf("applied = %v，期望 true", body["applied"])
	}
	if body["rows"] != float64(2) || body["cols"] != float64(1) {
		t.Fatalf("矩阵尺寸 = %v×%v，期望 2×1", body["rows"], body["cols"])
	}
	cells, ok := body["cells"].([]any)
	if !ok || len(cells) != 2 {
		t.Fatalf("cells = %v", body["cells"])
	}

	// 对角线重复 token → matrix_span
	res, body = doJSON(t, "POST", ts.URL+"/api/layout", map[string]any{
		"project": p.ID, "matrix": [][]string{{"a", "b"}, {"b", "a"}},
	})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("非矩形跨格应 400，得到 %d", res.StatusCode)
	}
	if code := errorCode(body); code != "matrix_span" {
		t.Fatalf("错误码 = %q，期望 matrix_span", code)
	}

	// 未知 token → matrix_ref
	res, body = doJSON(t, "POST", ts.URL+"/api/layout", map[string]any{
		"project": p.ID, "matrix": [][]string{{"nope"}},
	})
	if code := errorCode(body); code != "matrix_ref" {
		t.Fatalf("错误码 = %q，期望 matrix_ref", code)
	}
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("未知 token 应 400，得到 %d", res.StatusCode)
	}

	// dry_run 不落库
	res, body = doJSON(t, "POST", ts.URL+"/api/layout", map[string]any{
		"project": p.ID, "matrix": [][]string{{"a"}}, "dry_run": true,
	})
	if res.StatusCode != http.StatusOK || body["applied"] != false {
		t.Fatalf("dry_run 响应异常: %d %v", res.StatusCode, body)
	}
}
