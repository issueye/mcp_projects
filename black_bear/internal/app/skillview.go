package app

// 本文件是「技能文件」弹层：左边列出 SKILL.md 所在目录（技能可能带脚本/参考资料/素材，
// 不止一个 SKILL.md），右边显示选中文件的原文。

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"blackbear/internal/model"

	"github.com/egoist/mygo/ui"
	mdview "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const (
	// skillTreeMaxDepth 是目录树展开深度上限，避免异常目录把弹层撑爆。
	skillTreeMaxDepth = 5
	// skillTreeMaxFiles 是目录树最多扫描的条目数（含目录），超出时给一条提示。
	// 目录默认折叠，所以这个上限只影响扫描/内存，不会一次画出几千行。
	skillTreeMaxFiles = 5000
	// skillTreeAutoExpandMax 是"打开弹层时自动展开"的顶层目录大小上限。
	// 小目录（references/scripts/templates 这类）直接展示；assets 这种几百个
	// SVG 的大目录保持折叠，点一下再展开。
	skillTreeAutoExpandMax = 20
	// skillPreviewMaxBytes 是右侧预览的上限；超出部分不读进内存，避免大文件卡顿。
	skillPreviewMaxBytes = 1 << 20
)

// skillFileEntry 是目录树里的一行。Rel 以 / 分隔且相对技能目录，Depth 只用于缩进。
type skillFileEntry struct {
	Rel   string
	Name  string
	Depth int
	Dir   bool
	Size  int64
	Note  bool // 读取失败/目录过大等提示行，不可点击
}

// openSkillView 打开技能文件弹层：扫目录、默认选中 SKILL.md（或 s.Path 的文件名）。
func (a *App) openSkillView(s model.Skill) {
	a.skillViewOpen = true
	a.skillViewTitle = firstNonEmpty(s.Name, s.ID)
	a.skillViewDir = ""
	a.skillViewFiles = nil
	a.skillViewExpanded = map[string]bool{}
	a.skillViewSel = ""
	a.skillViewText = ""
	a.skillViewPreview = ""
	a.skillViewErr = ""
	a.skillViewBinary = false
	a.skillViewTruncated = false
	a.skillViewSize = 0
	a.skillViewMode = 0 // 新打开默认看 Markdown 渲染视图

	if strings.TrimSpace(s.Path) == "" {
		a.skillViewErr = "该 SKILL 没有文件路径，无法列出技能目录"
		return
	}
	dir := filepath.Dir(s.Path)
	a.skillViewDir = dir

	files, err := collectSkillFiles(dir)
	if err != nil {
		a.skillViewErr = err.Error()
		return
	}
	a.skillViewFiles = files
	a.skillViewExpanded = autoExpandSkillDirs(files)

	// 默认打开 SKILL.md（或扫描到的 *.skill.md）；没有就退回第一个文件。
	want := filepath.Base(s.Path)
	if !hasSkillFile(files, want) {
		want = ""
		for _, f := range files {
			if !f.Dir && !f.Note {
				want = f.Rel
				break
			}
		}
	}
	if want != "" {
		a.loadSkillViewFile(want)
	}
}

// collectSkillFiles 递归列出技能目录。目录排在文件前，隐藏 .git 与 node_modules。
func collectSkillFiles(root string) ([]skillFileEntry, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("读取技能目录 %s 失败(检查路径与权限): %w", root, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s 不是目录", root)
	}

	out := make([]skillFileEntry, 0, 32)
	truncated := false
	var walk func(abs, rel string, depth int)
	walk = func(abs, rel string, depth int) {
		if truncated || depth > skillTreeMaxDepth {
			return
		}
		entries, err := os.ReadDir(abs)
		if err != nil {
			out = append(out, skillFileEntry{
				Rel: rel, Name: filepath.Base(abs) + "（读取失败）", Depth: depth, Dir: true, Note: true,
			})
			return
		}
		sort.Slice(entries, func(i, j int) bool {
			di, dj := entries[i].IsDir(), entries[j].IsDir()
			if di != dj {
				return di // 目录在前
			}
			ri, rj := skillFileRank(entries[i].Name()), skillFileRank(entries[j].Name())
			if ri != rj {
				return ri < rj // SKILL.md 排在普通文件前
			}
			return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
		})
		for _, e := range entries {
			if truncated {
				return // 子目录已报过上限，不再重复追加提示
			}
			if len(out) >= skillTreeMaxFiles {
				truncated = true
				out = append(out, skillFileEntry{
					Name: fmt.Sprintf("… 目录过大，仅显示前 %d 项", skillTreeMaxFiles), Depth: depth, Note: true,
				})
				return
			}
			name := e.Name()
			if e.Type()&os.ModeSymlink != 0 {
				continue // 不跟随符号链接，避免环
			}
			if e.IsDir() && (name == ".git" || name == "node_modules") {
				continue
			}
			child := name
			if rel != "" {
				child = rel + "/" + name
			}
			if e.IsDir() {
				out = append(out, skillFileEntry{Rel: child, Name: name, Depth: depth, Dir: true})
				walk(filepath.Join(abs, name), child, depth+1)
				continue
			}
			info, err := e.Info()
			if err != nil {
				out = append(out, skillFileEntry{Rel: child, Name: name, Depth: depth, Note: true})
				continue
			}
			out = append(out, skillFileEntry{Rel: child, Name: name, Depth: depth, Size: info.Size()})
		}
	}
	walk(root, "", 0)
	return out, nil
}

// loadSkillViewFile 读右侧预览。文本文件原样显示；二进制只给大小，不把乱码塞进界面。
func (a *App) loadSkillViewFile(rel string) {
	a.skillViewSel = rel
	a.skillViewText = ""
	a.skillViewPreview = ""
	a.skillViewErr = ""
	a.skillViewBinary = false
	a.skillViewTruncated = false
	a.skillViewSize = 0
	if a.skillViewDir == "" {
		return
	}

	abs := filepath.Join(a.skillViewDir, filepath.FromSlash(rel))
	st, err := os.Stat(abs)
	if err != nil {
		a.skillViewErr = fmt.Sprintf("读取 %s 失败: %v", rel, err)
		return
	}
	if st.IsDir() {
		a.skillViewErr = rel + " 是目录"
		return
	}
	a.skillViewSize = st.Size()

	// 已知二进制后缀先别读内容:技能目录里可能放了几十 MB 的图片/压缩包。
	if skillPreviewBinaryExt(rel) {
		a.skillViewBinary = true
		return
	}

	f, err := os.Open(abs)
	if err != nil {
		a.skillViewErr = fmt.Sprintf("读取 %s 失败: %v", rel, err)
		return
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, skillPreviewMaxBytes+1))
	if err != nil {
		a.skillViewErr = fmt.Sprintf("读取 %s 失败: %v", rel, err)
		return
	}
	if len(raw) > skillPreviewMaxBytes {
		raw = raw[:skillPreviewMaxBytes]
		a.skillViewTruncated = true
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		a.skillViewBinary = true
		return
	}
	a.skillViewText = string(raw)
	if skillFileIsMarkdown(rel) {
		a.skillViewPreview = markdownPreviewText(a.skillViewText)
	}
}

// skillViewDialog 画左右布局：左目录，右原文。
func (a *App) skillViewDialog(c *ui.Context) {
	if !a.skillViewOpen {
		return
	}
	tk := theme.TokensOf(c)
	feedback.Modal(c, &a.skillViewOpen, feedback.ModalProps{
		Title:    "技能文件 · " + a.skillViewTitle,
		Width:    1040,
		NoFooter: true,
	}, func() {
		ui.Row(c).Height(600).FillWidth().Children(func() {
			// 左：技能目录。固定窄栏，目录深了靠缩进区分。
			ui.Column(c).Width(280).FillHeight().Children(func() {
				ui.Row(c).Height(36).Padding(8, 10).AlignItems(ui.Center).Children(func() {
					display.Text(c, "技能目录", display.TextProps{FontSize: 11, Strong: true}).Grow(1)
					display.Text(c, fmt.Sprintf("%d 项", skillFileCount(a.skillViewFiles)),
						display.TextProps{FontSize: 9, Type: display.TextSecondary})
				})
				a.skillTree(c, tk)
			})
			ui.Box(c).Width(1).FillHeight().Background(tk.BorderSecondary)
			// 右：选中文件原文。
			ui.Column(c).Grow(1).FillHeight().Children(func() {
				a.skillFileHeader(c, tk)
				a.skillFileBody(c, tk)
			})
		})
	})
}

// skillTree 是左栏滚动目录树。
func (a *App) skillTree(c *ui.Context, tk *theme.Tokens) {
	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(6).Gap(1).Children(func() {
			if a.skillViewErr != "" && len(a.skillViewFiles) == 0 {
				display.Text(c, "目录读取失败", display.TextProps{FontSize: 10, Type: display.TextDanger})
				return
			}
			if len(a.skillViewFiles) == 0 {
				display.Text(c, "目录为空", display.TextProps{FontSize: 10, Type: display.TextSecondary})
				return
			}
			for _, f := range a.skillViewFiles {
				f := f
				if !a.skillNodeVisible(f) {
					continue
				}
				switch {
				case f.Note:
					display.Text(c, f.Name, display.TextProps{
						FontSize: 9, Type: display.TextSecondary,
					}).PaddingStart(8 + float32(f.Depth)*12)
				case f.Dir:
					a.skillTreeDirRow(c, tk, f)
				case a.skillTreeFileRow(c, tk, f):
					a.loadSkillViewFile(f.Rel)
				}
			}
		})
	})
	area.Grow(1).FillWidth()
}

// skillTreeDirRow 画一个可折叠目录行。点击只切换展开状态，不改变右侧文件。
func (a *App) skillTreeDirRow(c *ui.Context, tk *theme.Tokens, f skillFileEntry) {
	open := a.skillViewExpanded[f.Rel]
	row := ui.ButtonBase(c).Label(f.Name).AlignSelf(ui.Stretch).Height(24).
		Padding(2, 6, 2, 8+float32(f.Depth)*12).Radius(6).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(tk.FillQuaternary)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			chevron := lucide.ChevronRight()
			if open {
				chevron = lucide.ChevronDown()
			}
			ui.Icon(c, chevron).FontSize(10).TextColor(tk.TextTertiary)
			folder := lucide.Folder()
			if open {
				folder = lucide.FolderOpen()
			}
			ui.Icon(c, folder).FontSize(12).TextColor(tk.TextTertiary)
			display.Text(c, f.Name, display.TextProps{
				FontSize: 10, Type: display.TextSecondary, Rows: 1,
			}).Grow(1)
		})
	})
	if row.Clicked() {
		if a.skillViewExpanded == nil {
			a.skillViewExpanded = map[string]bool{}
		}
		a.skillViewExpanded[f.Rel] = !open
	}
}

// skillTreeFileRow 画一个可点击文件行；被点的这一帧返回 true。
func (a *App) skillTreeFileRow(c *ui.Context, tk *theme.Tokens, f skillFileEntry) bool {
	selected := f.Rel == a.skillViewSel
	row := ui.ButtonBase(c).Label(f.Name).AlignSelf(ui.Stretch).Height(26).
		Padding(2, 6, 2, 8+float32(f.Depth)*12).Radius(6).Cursor(ui.CursorPointer)
	if selected {
		row.Background(tk.FillSecondary)
	} else if row.Hovered() {
		row.Background(tk.FillQuaternary)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, skillFileIcon(f.Name)).FontSize(12).TextColor(tk.TextTertiary)
			display.Text(c, f.Name, display.TextProps{FontSize: 10, Rows: 1}).Grow(1)
			display.Text(c, humanBytes(f.Size), display.TextProps{
				FontSize: 9, Type: display.TextSecondary,
			})
		})
	})
	return row.Clicked()
}

// skillFileHeader 是右栏顶部：相对路径 + 大小/状态 + 复制原文。
func (a *App) skillFileHeader(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Height(36).Padding(8, 10).Gap(8).AlignItems(ui.Center).Children(func() {
		if a.skillViewSel == "" {
			display.Text(c, "未选择文件", display.TextProps{FontSize: 11, Type: display.TextSecondary}).Grow(1)
			return
		}
		display.Text(c, a.skillViewSel, display.TextProps{
			FontSize: 10, Code: true, Rows: 1,
		}).Grow(1)
		if a.skillViewBinary {
			display.Tag(c, "二进制", display.TagProps{Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray})
		} else {
			display.Text(c, humanBytes(a.skillViewSize), display.TextProps{
				FontSize: 9, Type: display.TextSecondary,
			})
			if a.skillViewTruncated {
				display.Tag(c, "已截断", display.TagProps{Size: theme.Small, Variant: display.TagOutlined, Color: display.TagWarning})
			}
			if skillFileIsMarkdown(a.skillViewSel) {
				action.Segmented(c, &a.skillViewMode, []string{"预览", "源码"}, action.SegmentedProps{
					Variant: action.SegmentedOutlined, Size: theme.Small,
				})
			}
			if a.skillViewText != "" {
				action.CopyButton(c, a.skillViewText, action.CopyButtonProps{Size: theme.Small})
			}
		}
	})
	layout.Divider(c, layout.DividerProps{})
}

// skillFileBody 是右栏内容区。错误/空文件/二进制都给明确说明。
func (a *App) skillFileBody(c *ui.Context, tk *theme.Tokens) {
	if a.skillViewErr != "" {
		ui.Column(c).Padding(12).Children(func() {
			feedback.Alert(c, "读取失败", feedback.AlertProps{Type: feedback.Error, Description: a.skillViewErr})
		})
		return
	}
	if a.skillViewSel == "" {
		ui.Column(c).Fill().Center().Children(func() {
			display.Empty(c, display.EmptyProps{
				Title:       "从左侧选一个文件",
				Description: "技能目录里除 SKILL.md 外还可能有脚本、参考资料与素材。",
			})
		})
		return
	}
	if a.skillViewBinary {
		ui.Column(c).Padding(12).Children(func() {
			feedback.Alert(c, "二进制文件", feedback.AlertProps{
				Type:        feedback.Info,
				Description: fmt.Sprintf("%s（%s）不在文本视图里预览。", a.skillViewSel, humanBytes(a.skillViewSize)),
			})
		})
		return
	}
	if strings.TrimSpace(a.skillViewText) == "" {
		ui.Column(c).Padding(12).Children(func() {
			feedback.Alert(c, "文件为空", feedback.AlertProps{
				Type: feedback.Warning, Description: a.skillViewSel + " 没有文本内容。",
			})
		})
		return
	}

	// Markdown 默认看渲染视图；切到「源码」就是下面的等宽原文。
	if skillFileIsMarkdown(a.skillViewSel) && a.skillViewMode == 0 {
		if strings.TrimSpace(a.skillViewPreview) == "" {
			ui.Column(c).Padding(12).Children(func() {
				feedback.Alert(c, "预览为空", feedback.AlertProps{
					Type:        feedback.Warning,
					Description: "这个 Markdown 只有 frontmatter 或正文为空；切到「源码」可看完整文件。",
				})
			})
			return
		}
		ui.Column(c).Gap(6).Padding(10, 14, 14, 14).Grow(1).Children(func() {
			if a.skillViewTruncated {
				display.Text(c, "文件超过 1 MiB，只显示前 1 MiB。", display.TextProps{
					FontSize: 9, Type: display.TextWarning,
				})
			}
			area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
				ui.Column(c).FillWidth().Children(func() {
					md := mdview.View(c, a.skillViewPreview, &mdview.Options{
						Theme:    skillMarkdownTheme(tk),
						WrapCode: true,
					})
					md.FillWidth()
				})
			})
			area.Grow(1).FillWidth()
		})
		return
	}

	ui.Column(c).Gap(6).Padding(8, 10, 10, 10).Grow(1).Children(func() {
		if a.skillViewTruncated {
			display.Text(c, "文件超过 1 MiB，只显示前 1 MiB。", display.TextProps{
				FontSize: 9, Type: display.TextWarning,
			})
		}
		area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Both, Fade: true}, func() {
			ui.Column(c).Padding(8).FillWidth().Children(func() {
				a.codeBlock(c, tk, a.skillViewText, 0)
			})
		})
		area.Grow(1).FillWidth()
	})
}

// autoExpandSkillDirs 打开弹层时自动展开小的顶层目录。
// 大目录（例如带几百个 SVG 的 assets）保持折叠，避免一次构建上千行。
func autoExpandSkillDirs(files []skillFileEntry) map[string]bool {
	expanded := map[string]bool{}
	for _, f := range files {
		if !f.Dir || strings.Contains(f.Rel, "/") {
			continue
		}
		n := 0
		for _, g := range files {
			if !g.Note && strings.HasPrefix(g.Rel, f.Rel+"/") {
				n++
			}
		}
		if n <= skillTreeAutoExpandMax {
			expanded[f.Rel] = true
		}
	}
	return expanded
}

// skillNodeVisible 判断一行是否在已展开的目录链下。折叠目录的后代不画。
func (a *App) skillNodeVisible(f skillFileEntry) bool {
	if !strings.Contains(f.Rel, "/") {
		return true // 顶层：SKILL.md 与顶层目录/文件
	}
	parent := path.Dir(f.Rel)
	for parent != "." && parent != "/" {
		if !a.skillViewExpanded[parent] {
			return false
		}
		parent = path.Dir(parent)
	}
	return true
}

// hasSkillFile 判断目录树里是否有一个相对路径。
func hasSkillFile(files []skillFileEntry, rel string) bool {
	for _, f := range files {
		if !f.Dir && !f.Note && f.Rel == rel {
			return true
		}
	}
	return false
}

// skillFileCount 返回目录树里真实条目数（不含提示行）。
func skillFileCount(files []skillFileEntry) int {
	n := 0
	for _, f := range files {
		if !f.Note {
			n++
		}
	}
	return n
}

// markdownPreviewText 去掉 Markdown 开头的 YAML frontmatter。
// SKILL.md 的 frontmatter 是元数据，不是正文；渲染视图从正文开始，
// 元数据仍在详情面板与「源码」里可见。
func markdownPreviewText(text string) string {
	text = strings.TrimPrefix(text, "\uFEFF")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return text
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.Join(lines[i+1:], "\n")
		}
	}
	return text // 没有闭合的 frontmatter，按普通 Markdown 处理
}

// skillFileIsMarkdown 判断文件是否可以用渲染视图打开。
func skillFileIsMarkdown(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// skillMarkdownTheme 把墨·纸 Token 映射到 mygo 的 Markdown 主题。
// 用 mygo 的 markdown 包而不是 lobe 的:后者 import 了 code 包,会把 rsc.io/qr
// 拉进 go.sum,违反本模块的依赖白名单。
func skillMarkdownTheme(tk *theme.Tokens) *mdview.Theme {
	return &mdview.Theme{
		FontSize:       13,
		LineHeight:     1.7,
		Text:           tk.Text,
		Muted:          tk.TextSecondary,
		Link:           tk.InfoText,
		Strong:         tk.Text,
		StrongWeight:   600,
		Code:           tk.Text,
		CodeBackground: tk.FillSecondary,
		BlockSpacing:   0.75,
		ItemSpacing:    0.25,
		QuoteBar:       tk.Border,
		QuoteText:      tk.TextSecondary,
		QuoteBarWidth:  3,
		Alerts:         [5]ui.Color{tk.Info, tk.Success, tk.Purple, tk.Warning, tk.Error},
		Rule:           tk.Border,
		TableBorder:    tk.BorderSecondary,
		TableHeader:    tk.FillQuaternary,
		TableCellPadding: [2]float32{
			1, 0.75,
		},
		Checkbox: tk.Primary,
	}
}

// skillFileRank 把 SKILL.md 排在普通文件前（目录仍整体在前）。
func skillFileRank(name string) int {
	lower := strings.ToLower(name)
	if lower == "skill.md" || strings.HasSuffix(lower, ".skill.md") {
		return 0
	}
	return 1
}

// skillFileIcon 按扩展名挑一个文件图标；目录图标在目录行单独用。
func skillFileIcon(name string) *ui.SVG {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".txt":
		return lucide.FileText()
	case ".json", ".yaml", ".yml", ".toml":
		return lucide.Braces()
	case ".go", ".js", ".ts", ".py", ".sh", ".ps1":
		return lucide.FileCode()
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico":
		return lucide.FileImage()
	default:
		return lucide.File()
	}
}

// skillPreviewBinaryExt 按常见二进制后缀先判一次，避免把大图片整块读进内存。
func skillPreviewBinaryExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".bmp",
		".pdf", ".zip", ".gz", ".7z", ".tar", ".rar",
		".exe", ".dll", ".so", ".dylib", ".bin",
		".woff", ".woff2", ".ttf", ".otf",
		".mp3", ".wav", ".mp4", ".mov", ".avi", ".webm",
		".db", ".sqlite":
		return true
	}
	return false
}

// humanBytes 把字节数缩成便于扫视的字符串。
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
