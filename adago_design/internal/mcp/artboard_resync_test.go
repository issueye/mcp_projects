package mcp

import (
	"strings"
	"testing"

	"adagodesign/internal/canvas"
)

// canvas_resync_artboards：显式画板重同步的 MCP 契约。
func TestResyncArtboardsTool(t *testing.T) {
	sess, d := newTestSession(t)
	pid := testProject(t, d)
	n := seedNode(t, d, canvas.Node{
		Title: "组件", Kind: canvas.KindComponent, Artboard: "iphone-15",
		Width: 420, Height: 320, HTML: "<p>x</p>",
	})
	// 整页稿常比画板高（iphone-15 画板 852、BodyHeight 764，实测/作者设定 903）：
	// 重同步只纠正宽度，绝不压缩高度（否则页面底部被裁）。
	tall := seedNode(t, d, canvas.Node{
		Title: "整页", Kind: canvas.KindScreen, Artboard: "iphone-15",
		Width: 420, Height: 903, HTML: "<p>y</p>",
	})
	// 低于画板下限的节点补到下限。
	short := seedNode(t, d, canvas.Node{
		Title: "矮整页", Kind: canvas.KindScreen, Artboard: "iphone-15",
		Width: 420, Height: 320, HTML: "<p>z</p>",
	})

	res := callTool(t, sess, "canvas_resync_artboards", map[string]any{"project": pid})
	if res.IsError {
		t.Fatalf("工具失败: %s", contentText(t, res))
	}
	txt := contentText(t, res)
	// 组件：只纠正宽度
	if !strings.Contains(txt, "393×320") {
		t.Fatalf("文本缺少调整结果: %s", txt)
	}
	// 整页：宽度纠正，高度保持 903（不能被压成 764）
	if !strings.Contains(txt, "420×903 → 393×903") {
		t.Fatalf("整页高度不应被压缩: %s", txt)
	}
	// 矮整页：补到 BodyHeight（iphone-15 = 852-54-34）
	if !strings.Contains(txt, "393×764") {
		t.Fatalf("低于画板下限的节点应补到 393×764: %s", txt)
	}
	got, err := d.Store.Get(n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Width != 393 || got.Height != 320 {
		t.Fatalf("组件尺寸 = %dx%d，期望 393x320（高度保持客户端实测）", got.Width, got.Height)
	}
	gotTall, _ := d.Store.Get(tall.ID)
	if gotTall.Width != 393 || gotTall.Height != 903 {
		t.Fatalf("整页尺寸 = %dx%d，期望 393x903（高度不得压缩）", gotTall.Width, gotTall.Height)
	}
	gotShort, _ := d.Store.Get(short.ID)
	if gotShort.Width != 393 || gotShort.Height != 764 {
		t.Fatalf("矮整页尺寸 = %dx%d，期望 393x764（补齐下限）", gotShort.Width, gotShort.Height)
	}

	// 再调一次应幂等：没有需要调整的节点
	res = callTool(t, sess, "canvas_resync_artboards", map[string]any{"project": pid})
	if res.IsError || !strings.Contains(contentText(t, res), "没有需要调整") {
		t.Fatalf("幂等调用异常: %s", contentText(t, res))
	}

	// project 省略 = 全部项目
	res = callTool(t, sess, "canvas_resync_artboards", map[string]any{})
	if res.IsError {
		t.Fatalf("全局调用失败: %s", contentText(t, res))
	}
}

func TestResyncArtboardsToolListed(t *testing.T) {
	sess, _ := newTestSession(t)
	tools, err := listTools(sess)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "canvas_resync_artboards" {
			return
		}
	}
	t.Fatal("缺少工具 canvas_resync_artboards")
}
