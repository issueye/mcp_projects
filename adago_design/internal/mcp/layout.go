package mcp

import (
	"context"
	"fmt"
	"strings"

	"adagodesign/internal/canvas"
)

// canvas_layout：按「二维矩阵编码」重新排版画稿。
//
// 设计动机：坐标是画布上最贵的模型输入 —— 它要读节点尺寸、心算列宽行高、再
// 逐个 canvas_move；只要有一张稿尺寸记错，整行就会错位重来。矩阵排版把这一步
// 压成一张「谁挨着谁」的表：Agent 只写行 × 列，宽度/高度/间距由引擎按节点
// 真实尺寸推导。重复同一个 token 填满相邻矩形 = 跨行跨列（CSS grid-template-areas）。
// 解析规则见 internal/canvas/matrix.go。

type layoutIn struct {
	Project string `json:"project,omitempty" jsonschema:"只排版该项目；留空时按全部节点推断（跨多个项目会报 project_required）"`
	// matrix 的 JSON 类型是二维单元格数组（格子可写字符串或数字序号；
	// 也可直接给行数组/多行文本，见 canvas.Matrix）
	Matrix      canvas.Matrix     `json:"matrix" jsonschema:"二维矩阵编码：行 × 列的格子填节点引用（ID / 1 起序号 / 标题 / aliases 别名），二维数组里也可直接写数字序号；同一 token 连续填满矩形即跨行跨列；空位写 - 或 0。也接受按行书写的字符串数组或多行文本（空白或 | 分列，含空格的标题用双引号）"`
	Aliases     map[string]string `json:"aliases,omitempty" jsonschema:"token → 节点 ID 的别名表，便于用短名字写矩阵"`
	Gap         *float64          `json:"gap,omitempty" jsonschema:"格子间距（px），默认 48；0 表示紧贴"`
	Align       string            `json:"align,omitempty" jsonschema:"节点在格子内的对齐：start|center|end，默认 start"`
	OriginX     *float64          `json:"origin_x,omitempty" jsonschema:"矩阵左上角 X；默认沿用被引用节点的最小 X（排版不会整块飞走）"`
	OriginY     *float64          `json:"origin_y,omitempty" jsonschema:"矩阵左上角 Y；默认沿用被引用节点的最小 Y"`
	RefitFrames *bool             `json:"refit_frames,omitempty" jsonschema:"是否让未被矩阵引用的分组框重新包住成员，默认 true"`
	DryRun      bool              `json:"dry_run,omitempty" jsonschema:"只计算不落库：返回将排成的坐标，适合先核对再应用"`
}

type layoutOut struct {
	canvas.GridLayoutResult
}

// emptyLayoutOut 给 isError 结果一个切片非 nil 的可校验输出（mcp-go 会校验
// structuredContent，nil 切片会被判成 null 而校验失败）。
func emptyLayoutOut(project string, dryRun bool) layoutOut {
	return layoutOut{GridLayoutResult: canvas.GridLayoutResult{
		Project: project, DryRun: dryRun,
		Cells:    []canvas.GridCell{},
		Unplaced: []canvas.GridNodeRef{},
		Frames:   []canvas.GridFrameRefit{},
	}}
}

func layoutTool(d Deps) Handler[layoutIn, layoutOut] {
	return func(ctx context.Context, in layoutIn) (*CallToolResult, layoutOut, error) {
		out := emptyLayoutOut(in.Project, in.DryRun)
		if len(in.Matrix) == 0 {
			return failWith(out, "matrix_empty", "matrix 不能为空",
				"按行写矩阵，如 matrix=\"登录页 登录页 详情\\n说明 说明 详情\"；格子填节点 ID / 序号 / 标题")
		}
		res, err := d.Store.ApplyGridLayout(in.Project, canvas.GridLayoutSpec{
			Matrix: in.Matrix, Aliases: in.Aliases, Gap: in.Gap, Align: in.Align,
			OriginX: in.OriginX, OriginY: in.OriginY,
			RefitFrames: in.RefitFrames, DryRun: in.DryRun,
		})
		if err != nil {
			return projectFail[layoutOut](out, err, in.Project)
		}
		return textResult(renderGridLayout(res)), layoutOut{GridLayoutResult: res}, nil
	}
}

// renderGridLayout 把排版结果写成 Agent 能一眼核对的文本：每个格子「谁、在哪」，
// 加上未引用节点与分组框重算，最后给一条下一步提示。
func renderGridLayout(res canvas.GridLayoutResult) string {
	var sb strings.Builder
	state := "已排版"
	if res.DryRun {
		state = "试排（dry_run，未落库）"
	}
	fmt.Fprintf(&sb, "矩阵 %d×%d %s：移动 %d 张画稿", res.Rows, res.Cols, state, res.Moved)
	if len(res.Frames) > 0 {
		fmt.Fprintf(&sb, "，重算 %d 个分组框", len(res.Frames))
	}
	fmt.Fprintf(&sb, "（原点 %g,%g，间距 %g，对齐 %s）。\n", res.OriginX, res.OriginY, res.Gap, res.Align)

	for i, cell := range res.Cells {
		if i >= 12 {
			fmt.Fprintf(&sb, "… 其余 %d 格见结构化输出 cells。\n", len(res.Cells)-12)
			break
		}
		span := ""
		switch {
		case cell.ColSpan > 1 && cell.RowSpan > 1:
			span = fmt.Sprintf("跨%d×%d ", cell.ColSpan, cell.RowSpan)
		case cell.ColSpan > 1:
			span = fmt.Sprintf("跨%d列 ", cell.ColSpan)
		case cell.RowSpan > 1:
			span = fmt.Sprintf("跨%d行 ", cell.RowSpan)
		}
		fmt.Fprintf(&sb, "  [%d,%d] %s%s → 「%s」(%s) %d×%d @ %g,%g\n",
			cell.Row, cell.Col, span, cell.Token, firstNonEmpty(cell.Title, "无标题"),
			cell.NodeID, cell.Width, cell.Height, cell.X, cell.Y)
	}
	if len(res.Unplaced) > 0 {
		names := make([]string, 0, len(res.Unplaced))
		for i, n := range res.Unplaced {
			if i >= 8 {
				names = append(names, fmt.Sprintf("…共 %d 张", len(res.Unplaced)))
				break
			}
			names = append(names, fmt.Sprintf("「%s」(%s)", firstNonEmpty(n.Title, "无标题"), n.NodeID))
		}
		fmt.Fprintf(&sb, "未引用（原地不动）：%s。\n", strings.Join(names, "、"))
	}
	if len(res.Frames) > 0 {
		frames := make([]string, 0, len(res.Frames))
		for i, f := range res.Frames {
			if i >= 6 {
				frames = append(frames, fmt.Sprintf("…共 %d 个", len(res.Frames)))
				break
			}
			frames = append(frames, fmt.Sprintf("「%s」(%s) %d×%d @ %g,%g",
				firstNonEmpty(f.Title, "分组框"), f.NodeID, f.Width, f.Height, f.X, f.Y))
		}
		fmt.Fprintf(&sb, "分组框已跟随成员重算：%s。\n", strings.Join(frames, "；"))
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(&sb, "提示：%s。\n", strings.TrimSuffix(w, "。"))
	}
	if !res.DryRun {
		sb.WriteString("可用 canvas_screenshot 回看；整次排版可用 canvas_undo 一键撤销。")
	} else {
		sb.WriteString("dry_run 不落库；确认坐标无误后去掉 dry_run 再调用一次。")
	}
	return sb.String()
}
