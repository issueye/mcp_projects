package canvas

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// 二维矩阵排版（matrix layout）。
//
// 背景：让模型自己算 x/y 是画布上最贵的一步 —— 它得先读一遍节点尺寸、再
// 心算列宽行高、再把结果逐个写回 canvas_move；错一次就得重来。这里把「排版
// 意图」压缩成一张二维矩阵：行 × 列，每格写一个节点引用，同一个 token 出现在
// 相邻矩形里就表示跨行/跨列（类似 CSS grid-template-areas）。列宽/行高由引擎
// 按节点真实尺寸推导，Agent 只负责决定「谁挨着谁」。
//
// token 的解析顺序（同目录 SKILL.md 有同样一份说明）：
//   1. aliases 别名表（token → 节点 ID）
//   2. 节点 ID（n-xxxx）
//   3. 标题完全匹配（先区分大小写，再忽略大小写）
//   4. 标题唯一包含匹配（模糊兜底，命中多个时报 matrix_ambiguous）
//   5. 序号 1..N（按项目内节点创建时间升序编号，含分组框）
// 空单元格写 "" / - / . / _ / 0 / · （序号从 1 开始，所以 0 可以安全地表示空）。
//
// 布局不改变节点宽高（预览稿的尺寸是画板契约，改宽高会破版）；跨格只决定
// 节点落在哪片区域，放不下时自动撑开对应列/行。未被矩阵引用的节点原地不动，
// 但它们的所属分组框会按成员新位置重新包边（refit_frames）。

// 矩阵排版相关的稳定错误（MCP/HTTP 会翻译成稳定错误码）。
var (
	ErrMatrixEmpty           = errors.New("matrix is empty")
	ErrMatrixParse           = errors.New("matrix text cannot be parsed")
	ErrMatrixTooLarge        = errors.New("matrix is too large")
	ErrMatrixSpan            = errors.New("matrix span is not a rectangular area")
	ErrMatrixRef             = errors.New("matrix token references no node")
	ErrMatrixAmbiguous       = errors.New("matrix token matches multiple nodes")
	ErrMatrixDuplicateNode   = errors.New("matrix references the same node more than once")
	ErrMatrixNoNodes         = errors.New("project has no design nodes")
	ErrMatrixProjectRequired = errors.New("matrix layout needs exactly one project")
	ErrMatrixBadSpec         = errors.New("matrix layout spec is invalid")
)

const (
	matrixDefaultGap = 48.0
	matrixMaxGap     = 4000.0
	matrixMaxRows    = 200
	matrixMaxCols    = 64
	matrixMaxCells   = 4000
)

// Matrix 是二维矩阵编码：行 × 列的 token 表。
//
// 三种 JSON 写法都接受（Agent 容易写哪种就用哪种）：
//   - 二维数组：[["a","a","b"],["c","c","b"]]；格子也可以直接写数字序号 [1,1,2]
//   - 行字符串数组：["a a b","c c b"]
//   - 整段文本字符串："a a b\nc c b"
//
// 行文本里列用空白或 | 分隔；标题含空格时用双引号包起来（"登录 页"）。
// 这不是输出类型：结果里用 [][]string / GridCell 表达。
type Matrix [][]string

// UnmarshalJSON 兼容三种矩阵写法，把「行文本」当场解析成单元格。
func (m *Matrix) UnmarshalJSON(raw []byte) error {
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 {
		return ErrMatrixEmpty
	}
	switch trim[0] {
	case '"':
		var text string
		if err := json.Unmarshal(trim, &text); err != nil {
			return fmt.Errorf("%w: %v", ErrMatrixParse, err)
		}
		rows, err := ParseMatrixText(text)
		if err != nil {
			return err
		}
		*m = Matrix(rows)
		return nil
	case '[':
		// 1) 二维数组：格子可以是字符串、数字序号，或 null（空位）。
		var rowsRaw [][]json.RawMessage
		if err := json.Unmarshal(trim, &rowsRaw); err == nil {
			rows := make([][]string, 0, len(rowsRaw))
			for _, rowRaw := range rowsRaw {
				cells := make([]string, 0, len(rowRaw))
				for _, cellRaw := range rowRaw {
					cell, cerr := decodeMatrixCell(cellRaw)
					if cerr != nil {
						return cerr
					}
					cells = append(cells, cell)
				}
				rows = append(rows, cells)
			}
			*m = Matrix(rows)
			return nil
		}
		// 2) 一维数组：全是字符串 → 一行一个字符串（行文本）；
		//    否则（数字/null）→ 单行数值矩阵，如 [1,1,2]。
		var cellsRaw []json.RawMessage
		if err := json.Unmarshal(trim, &cellsRaw); err == nil {
			allStrings := len(cellsRaw) > 0
			for _, r := range cellsRaw {
				if !isJSONString(r) {
					allStrings = false
					break
				}
			}
			if allStrings {
				rows := make([][]string, 0, len(cellsRaw))
				for _, r := range cellsRaw {
					var line string
					if err := json.Unmarshal(r, &line); err != nil {
						return fmt.Errorf("%w: %v", ErrMatrixParse, err)
					}
					if strings.TrimSpace(line) == "" {
						continue
					}
					cells, perr := parseMatrixRow(line)
					if perr != nil {
						return perr
					}
					if len(cells) > 0 {
						rows = append(rows, cells)
					}
				}
				*m = Matrix(rows)
				return nil
			}
			cells := make([]string, 0, len(cellsRaw))
			for _, cellRaw := range cellsRaw {
				cell, cerr := decodeMatrixCell(cellRaw)
				if cerr != nil {
					return cerr
				}
				cells = append(cells, cell)
			}
			*m = Matrix{cells}
			return nil
		}
		return fmt.Errorf("%w: matrix 须是二维单元格数组，或按行书写的字符串数组", ErrMatrixParse)
	}
	return fmt.Errorf("%w: matrix 须是二维数组 / 行数组 / 多行文本", ErrMatrixParse)
}

// decodeMatrixCell 把二维数组里的一个格子转成 token：
// 字符串原样保留，数字按「序号」规范化（1 / 1.0 都写成 1），null 视为空位。
func decodeMatrixCell(raw json.RawMessage) (string, error) {
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 {
		return "", nil
	}
	switch trim[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trim, &s); err != nil {
			return "", fmt.Errorf("%w: %v", ErrMatrixParse, err)
		}
		return strings.TrimSpace(s), nil
	case 'n':
		if string(trim) == "null" {
			return "", nil
		}
	case 't', 'f', '{', '[':
		return "", fmt.Errorf("%w: 单元格只接受字符串 / 数字序号 / null，得到 %s", ErrMatrixParse, snippet(trim))
	default:
		var num json.Number
		if err := json.Unmarshal(trim, &num); err != nil {
			return "", fmt.Errorf("%w: 单元格 %s 不是数字: %v", ErrMatrixParse, snippet(trim), err)
		}
		return normalizeJSONNumber(num), nil
	}
	return "", fmt.Errorf("%w: 单元格只接受字符串 / 数字序号 / null，得到 %s", ErrMatrixParse, snippet(trim))
}

// normalizeJSONNumber 把 1 / 1.0 / 1e0 统一成 "1"，避免同一序号因写法不同匹配不到。
func normalizeJSONNumber(num json.Number) string {
	f, err := num.Float64()
	if err != nil {
		return string(num)
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// isJSONString 判断一个 JSON 值是不是字符串字面量。
func isJSONString(raw json.RawMessage) bool {
	trim := bytes.TrimSpace(raw)
	return len(trim) > 0 && trim[0] == '"'
}

// snippet 截断错误信息里的原始 JSON，避免超长矩阵把错误刷屏。
func snippet(raw []byte) string {
	const limit = 24
	s := string(raw)
	if len([]rune(s)) > limit {
		return string([]rune(s)[:limit]) + "…"
	}
	return s
}

// ParseMatrixText 把多行文本矩阵解析成行 × 列。
//
// 规则：换行分 行；空白或 | 分 列；双引号（含全角引号）包住的 token 里空格、
// | 都是字面量；空行忽略；每行末尾的 | 保留一个空单元格。行宽不一致不报错 ——
// 排版时会按最宽行补齐空格子。
func ParseMatrixText(text string) ([][]string, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	rows := make([][]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		cells, err := parseMatrixRow(line)
		if err != nil {
			return nil, err
		}
		if len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	if len(rows) == 0 {
		return nil, ErrMatrixEmpty
	}
	return rows, nil
}

// parseMatrixRow 解析一行 token：空白是软分隔（不产生空单元格），| 是硬分隔
// （两侧都占格），双引号包住的片段整体算一个 token。
func parseMatrixRow(line string) ([]string, error) {
	line = strings.ReplaceAll(line, "\u201c", `"`)
	line = strings.ReplaceAll(line, "\u201d", `"`)
	runes := []rune(line)
	var cells []string
	var buf strings.Builder
	started := false // 当前格是否已有内容（引号本身也算）
	quoted := false
	pipeEnd := false
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quoted {
			switch {
			case r == '\\' && i+1 < len(runes):
				i++
				buf.WriteRune(runes[i])
			case r == '"':
				quoted = false
			default:
				buf.WriteRune(r)
			}
			continue
		}
		switch {
		case r == '"':
			quoted = true
			started = true
			pipeEnd = false
		case r == '|':
			cells = append(cells, strings.TrimSpace(buf.String()))
			buf.Reset()
			started = false
			pipeEnd = true
		case unicode.IsSpace(r):
			if started || buf.Len() > 0 {
				cells = append(cells, strings.TrimSpace(buf.String()))
				buf.Reset()
				started = false
			}
			pipeEnd = false
		default:
			buf.WriteRune(r)
			started = true
			pipeEnd = false
		}
	}
	if quoted {
		return nil, fmt.Errorf("%w: 行内双引号未闭合：%s", ErrMatrixParse, line)
	}
	if buf.Len() > 0 || started {
		cells = append(cells, strings.TrimSpace(buf.String()))
	} else if pipeEnd {
		cells = append(cells, "")
	}
	return cells, nil
}

// isMatrixEmptyToken 判断 token 是否表示「空单元格」。
// 序号从 1 开始，因此 0 可以安全地当空位。
func isMatrixEmptyToken(tok string) bool {
	switch strings.TrimSpace(tok) {
	case "", "-", ".", "_", "0", "\u00b7", "\u2205", "...":
		return true
	}
	return false
}

// GridLayoutSpec 是一次矩阵排版请求。
type GridLayoutSpec struct {
	Matrix      Matrix            // 二维矩阵（token 表）
	Aliases     map[string]string // token → 节点 ID 的别名表
	Gap         *float64          // 格子间距，nil 用默认 48；不得为负
	Align       string            // 节点在格子内的对齐：start|center|end（默认 start）
	OriginX     *float64          // 矩阵左上角 X；nil 沿用现有节点最小 X
	OriginY     *float64          // 矩阵左上角 Y；nil 沿用现有节点最小 Y
	RefitFrames *bool             // 是否让未引用的分组框重新包住成员，nil = true
	DryRun      bool              // 只算不落库
}

// GridCell 是一个 token 的排版结果（一行结构化输出）。
type GridCell struct {
	Token   string  `json:"token"`
	NodeID  string  `json:"node_id"`
	Title   string  `json:"title,omitempty"`
	Kind    string  `json:"kind,omitempty"`
	Index   int     `json:"index"` // 1-based 创建序号，可直接写回矩阵
	Row     int     `json:"row"`
	Col     int     `json:"col"`
	RowSpan int     `json:"row_span"`
	ColSpan int     `json:"col_span"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Match   string  `json:"match,omitempty"` // alias|id|index|title|title_partial
}

// GridNodeRef 是矩阵未引用到的节点（原地不动）。
type GridNodeRef struct {
	NodeID string `json:"node_id"`
	Title  string `json:"title,omitempty"`
	Index  int    `json:"index"`
}

// GridFrameRefit 是跟随成员重算过的分组框。
type GridFrameRefit struct {
	NodeID  string  `json:"node_id"`
	Title   string  `json:"title,omitempty"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Members int     `json:"members"`
}

// GridLayoutResult 是矩阵排版结果。
type GridLayoutResult struct {
	Project  string           `json:"project"`
	Applied  bool             `json:"applied"`
	DryRun   bool             `json:"dry_run,omitempty"`
	Rows     int              `json:"rows"`
	Cols     int              `json:"cols"`
	Gap      float64          `json:"gap"`
	Align    string           `json:"align"`
	OriginX  float64          `json:"origin_x"`
	OriginY  float64          `json:"origin_y"`
	Moved    int              `json:"moved"`
	Cells    []GridCell       `json:"cells"`
	Unplaced []GridNodeRef    `json:"unplaced"`
	Frames   []GridFrameRefit `json:"frames"`
	Warnings []string         `json:"warnings,omitempty"`
}

// ApplyGridLayout 按二维矩阵重新排版项目节点。
//
// projectID 为空时按「全部节点」推断：全部节点同属一个项目则用它，跨多个项目
// 时返回 ErrMatrixProjectRequired（矩阵排版一次只作用于一块画布）。
// 每次调用只产生一条撤销记录（整次排版可一键回退）。
func (s *Store) ApplyGridLayout(projectID string, spec GridLayoutSpec) (GridLayoutResult, error) {
	res := GridLayoutResult{
		Applied: false, DryRun: spec.DryRun, Gap: matrixDefaultGap, Align: "start",
		Cells: []GridCell{}, Unplaced: []GridNodeRef{}, Frames: []GridFrameRefit{},
	}
	grid, rows, cols, err := normalizeGridMatrix(spec.Matrix)
	if err != nil {
		return res, err
	}
	align, err := normalizeGridAlign(spec.Align)
	if err != nil {
		return res, err
	}
	res.Align = align
	if spec.Gap != nil {
		g := *spec.Gap
		if math.IsNaN(g) || math.IsInf(g, 0) || g < 0 || g > matrixMaxGap {
			return res, fmt.Errorf("%w: gap 须在 0..%g 之间", ErrMatrixBadSpec, matrixMaxGap)
		}
		res.Gap = g
	}
	for name, p := range map[string]*float64{"origin_x": spec.OriginX, "origin_y": spec.OriginY} {
		if p == nil {
			continue
		}
		if math.IsNaN(*p) || math.IsInf(*p, 0) || math.Abs(*p) > 1e7 {
			return res, fmt.Errorf("%w: %s 超出合理范围", ErrMatrixBadSpec, name)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// 1) 候选节点 + 项目推断
	var candidates []*Node
	if projectID != "" {
		if _, ok := s.projects[projectID]; !ok {
			return res, ErrUnknownProject
		}
		res.Project = projectID
		for _, n := range s.nodes {
			if n.ProjectID == projectID {
				candidates = append(candidates, n)
			}
		}
	} else {
		projectsInUse := map[string]struct{}{}
		for _, n := range s.nodes {
			candidates = append(candidates, n)
			projectsInUse[n.ProjectID] = struct{}{}
		}
		if len(projectsInUse) > 1 {
			return res, fmt.Errorf("%w: 画布上有 %d 个项目的节点", ErrMatrixProjectRequired, len(projectsInUse))
		}
		for id := range projectsInUse {
			res.Project = id
		}
	}
	if len(candidates) == 0 {
		return res, fmt.Errorf("%w: 先 design_preview / design_screen / canvas_add 摆一张稿", ErrMatrixNoNodes)
	}
	res.Rows, res.Cols = rows, cols

	// 序号 = 项目内节点创建时间升序（与 canvas_list 的展示顺序无关，但稳定，
	// canvas_layout 的结果会把 index 一并返回）。
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].CreatedAt.Equal(candidates[j].CreatedAt) {
			return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
		}
		return candidates[i].ID < candidates[j].ID
	})
	byID := make(map[string]*Node, len(candidates))
	indexOf := make(map[string]int, len(candidates))
	for i, n := range candidates {
		byID[n.ID] = n
		indexOf[n.ID] = i + 1
	}

	// 2) 别名表校验（别名指向的节点必须在本项目内）
	if len(spec.Aliases) > 0 {
		for token, id := range spec.Aliases {
			if isMatrixEmptyToken(token) {
				return res, fmt.Errorf("%w: 别名不能占用空单元格 token %q", ErrMatrixBadSpec, token)
			}
			if _, ok := byID[id]; !ok {
				return res, fmt.Errorf("%w: 别名 %q 指向的节点 %q 不存在或不属于项目 %s",
					ErrMatrixRef, token, id, res.Project)
			}
		}
	}

	// 3) 逐格解析 token，相邻同 token 的区域合并成矩形
	type gridArea struct {
		token string
		node  *Node
		match string
		r0    int
		c0    int
		r1    int
		c1    int
		used  int
	}
	areas := make(map[string]*gridArea, 8)
	order := make([]*gridArea, 0, 8)
	nodeToken := make(map[string]string, 8)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			tok := grid[r][c]
			if isMatrixEmptyToken(tok) {
				continue
			}
			if a, ok := areas[tok]; ok {
				if r < a.r0 {
					a.r0 = r
				}
				if r > a.r1 {
					a.r1 = r
				}
				if c < a.c0 {
					a.c0 = c
				}
				if c > a.c1 {
					a.c1 = c
				}
				a.used++
				continue
			}
			n, match, rerr := resolveGridToken(tok, spec.Aliases, candidates, byID)
			if rerr != nil {
				// 指向其它项目的节点 ID 时给一条能自纠的提示（比「不认识的 token」有用）
				if other, ok := s.nodes[tok]; ok && other.ProjectID != res.Project && errors.Is(rerr, ErrMatrixRef) {
					return res, fmt.Errorf("%w: 节点 %s 属于项目 %s，矩阵排版一次只作用于一块画布",
						ErrMatrixProjectRequired, tok, other.ProjectID)
				}
				return res, rerr
			}
			// 矩阵里同一个节点只能出现一次：两个 token 指向同一张稿会互相抢位置
			if prev, dup := nodeToken[n.ID]; dup {
				return res, fmt.Errorf("%w: token %q 与 %q 都指向节点 %s",
					ErrMatrixDuplicateNode, prev, tok, n.ID)
			}
			nodeToken[n.ID] = tok
			a := &gridArea{token: tok, node: n, match: match, r0: r, c0: c, r1: r, c1: c, used: 1}
			areas[tok] = a
			order = append(order, a)
			if match == "title_partial" {
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"token %q 按标题模糊匹配到「%s」（%s）", tok, n.Title, n.ID))
			}
		}
	}
	if len(areas) == 0 {
		return res, fmt.Errorf("%w: 矩阵里没有任何节点引用", ErrMatrixEmpty)
	}

	// 4) 区域必须是矩形（同 token 的对角线出现、或 L 形都算写错）
	for _, a := range order {
		want := (a.r1 - a.r0 + 1) * (a.c1 - a.c0 + 1)
		if a.used != want {
			return res, fmt.Errorf("%w: token %q 占 %d 格但不是矩形（行 %d..%d，列 %d..%d，需要 %d 格）",
				ErrMatrixSpan, a.token, a.used, a.r0+1, a.r1+1, a.c0+1, a.c1+1, want)
		}
	}

	// 5) 原点：显式指定优先，否则沿用被引用节点的最小 X/Y（排版不至于整块飞走）
	originX, originY := math.Inf(1), math.Inf(1)
	for _, a := range order {
		if a.node.X < originX {
			originX = a.node.X
		}
		if a.node.Y < originY {
			originY = a.node.Y
		}
	}
	if spec.OriginX != nil {
		originX = *spec.OriginX
	}
	if spec.OriginY != nil {
		originY = *spec.OriginY
	}
	if math.IsInf(originX, 1) {
		originX = 80
	}
	if math.IsInf(originY, 1) {
		originY = 80
	}
	res.OriginX, res.OriginY = roundCoord(originX), roundCoord(originY)

	// 6) 列宽/行高：单格节点先定基准，跨格节点再摊开缺口
	gap := res.Gap
	colW := make([]float64, cols)
	rowH := make([]float64, rows)
	for _, a := range order {
		if a.c0 == a.c1 && float64(a.node.Width) > colW[a.c0] {
			colW[a.c0] = float64(a.node.Width)
		}
		if a.r0 == a.r1 && float64(a.node.Height) > rowH[a.r0] {
			rowH[a.r0] = float64(a.node.Height)
		}
	}
	for iter := 0; iter <= len(order); iter++ {
		grew := false
		for _, a := range order {
			if a.c1 > a.c0 {
				have := spanExtent(colW, a.c0, a.c1, gap)
				if need := float64(a.node.Width) - have; need > 0 {
					add := need / float64(a.c1-a.c0+1)
					for c := a.c0; c <= a.c1; c++ {
						colW[c] += add
					}
					grew = true
				}
			}
			if a.r1 > a.r0 {
				have := spanExtent(rowH, a.r0, a.r1, gap)
				if need := float64(a.node.Height) - have; need > 0 {
					add := need / float64(a.r1-a.r0+1)
					for r := a.r0; r <= a.r1; r++ {
						rowH[r] += add
					}
					grew = true
				}
			}
		}
		if !grew {
			break
		}
	}

	// 7) 网格坐标 → 每个节点的落点（只改坐标，不碰宽高）
	xs := make([]float64, cols+1)
	xs[0] = originX
	for c := 0; c < cols; c++ {
		xs[c+1] = xs[c] + colW[c] + gap
	}
	ys := make([]float64, rows+1)
	ys[0] = originY
	for r := 0; r < rows; r++ {
		ys[r+1] = ys[r] + rowH[r] + gap
	}

	now := time.Now()
	plan := make(map[string]Node, len(order))
	moved := 0
	sort.Slice(order, func(i, j int) bool {
		if order[i].r0 != order[j].r0 {
			return order[i].r0 < order[j].r0
		}
		return order[i].c0 < order[j].c0
	})
	for _, a := range order {
		areaW := xs[a.c1+1] - xs[a.c0] - gap
		areaH := ys[a.r1+1] - ys[a.r0] - gap
		x := xs[a.c0] + alignOffset(align, areaW-float64(a.node.Width))
		y := ys[a.r0] + alignOffset(align, areaH-float64(a.node.Height))
		x, y = roundCoord(x), roundCoord(y)
		n := *a.node
		if n.X != x || n.Y != y {
			n.X, n.Y = x, y
			n.UpdatedAt = now
			moved++
		}
		plan[n.ID] = n
		res.Cells = append(res.Cells, GridCell{
			Token: a.token, NodeID: n.ID, Title: n.Title, Kind: n.Kind,
			Index: indexOf[n.ID], Row: a.r0 + 1, Col: a.c0 + 1,
			RowSpan: a.r1 - a.r0 + 1, ColSpan: a.c1 - a.c0 + 1,
			X: n.X, Y: n.Y, Width: n.Width, Height: n.Height, Match: a.match,
		})
	}
	res.Moved = moved

	// 8) 分组框跟随成员：未被矩阵引用的 frame 按成员新包围盒重算
	//（沿用原框相对成员的外扩量，标题高度、内边距都不会丢）。
	refit := spec.RefitFrames == nil || *spec.RefitFrames
	frames := s.refitFramesLocked(candidates, nodeToken, plan, refit)
	if len(frames) > 0 {
		res.Frames = frames
	}
	if !refit {
		frameCount := 0
		for _, n := range candidates {
			if n.Kind == KindFrame {
				frameCount++
			}
		}
		if frameCount > 0 {
			res.Warnings = append(res.Warnings,
				fmt.Sprintf("refit_frames=false：%d 个分组框不会跟随成员移动", frameCount))
		}
	}

	// 9) 未引用节点（分组框单独在 res.Frames 里报告，不算「漏排」）。
	// 试排也要返回，Agent 才能在落库前核对「到底排了谁、漏了谁」。
	for _, n := range candidates {
		if _, ok := nodeToken[n.ID]; ok {
			continue
		}
		if n.Kind == KindFrame {
			continue
		}
		res.Unplaced = append(res.Unplaced, GridNodeRef{NodeID: n.ID, Title: n.Title, Index: indexOf[n.ID]})
	}
	if overlaps := gridOverlapCount(res.Unplaced, byID, plan); overlaps > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"%d 张未被引用的画稿与新排版区域重叠；把它们的 token 也写进矩阵，或先 canvas_move 挪开", overlaps))
	}

	// 10) 落库：整次排版一条撤销记录；几何全都没变就什么都不写（幂等）
	type gridChange struct {
		before Node
		after  Node
	}
	changes := make([]gridChange, 0, len(plan))
	for id, after := range plan {
		before, ok := s.nodes[id]
		if !ok {
			continue
		}
		if before.X == after.X && before.Y == after.Y &&
			before.Width == after.Width && before.Height == after.Height {
			continue // 坐标没动：不必写盘，也不该占一条撤销记录
		}
		changes = append(changes, gridChange{before: *before, after: after})
	}
	if spec.DryRun || len(changes) == 0 {
		return res, nil
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].after.ID < changes[j].after.ID })
	for _, ch := range changes {
		s.putNodeLocked(ch.after)
	}
	s.pushUndoLocked(undoEntry{
		desc: fmt.Sprintf("矩阵排版（%d×%d，%d 张画稿）", rows, cols, len(res.Cells)),
		undo: func() {
			for _, ch := range changes {
				s.putNodeLocked(ch.before)
			}
		},
		redo: func() {
			for _, ch := range changes {
				s.putNodeLocked(ch.after)
			}
		},
	})
	s.persistLocked()
	res.Applied = true
	return res, nil
}

// refitFramesLocked 重算未参与矩阵的分组框（调用方需持写锁）。
// plan 中已有新坐标的成员优先取 plan，其余取存储现值；返回确实变了的框。
func (s *Store) refitFramesLocked(candidates []*Node, placed map[string]string, plan map[string]Node, enabled bool) []GridFrameRefit {
	if !enabled {
		return nil
	}
	posOf := func(id string) (Node, bool) {
		if n, ok := plan[id]; ok {
			return n, true
		}
		n, ok := s.nodes[id]
		if !ok {
			return Node{}, false
		}
		return *n, true
	}

	type framePlan struct {
		frame   *Node
		members []*Node
		padL    float64
		padT    float64
		padR    float64
		padB    float64
	}
	var plans []framePlan
	for _, f := range candidates {
		if f.Kind != KindFrame {
			continue
		}
		if _, explicit := placed[f.ID]; explicit {
			continue // 矩阵显式摆了分组框，就尊重矩阵
		}
		members := s.frameMembersLocked(f, f.ProjectID)
		if len(members) == 0 {
			continue
		}
		minX, minY, maxX, maxY := gridBounds(members, func(n *Node) (float64, float64, int, int) {
			return n.X, n.Y, n.Width, n.Height
		})
		plans = append(plans, framePlan{
			frame: f, members: members,
			padL: minX - f.X,
			padT: minY - f.Y,
			padR: f.X + float64(f.Width) - maxX,
			padB: f.Y + float64(f.Height) - maxY,
		})
	}
	// 先建的框先算：嵌套框的子框已拿到新坐标，父框包围盒才准确
	sort.Slice(plans, func(i, j int) bool {
		if !plans[i].frame.CreatedAt.Equal(plans[j].frame.CreatedAt) {
			return plans[i].frame.CreatedAt.Before(plans[j].frame.CreatedAt)
		}
		return plans[i].frame.ID < plans[j].frame.ID
	})

	now := time.Now()
	out := make([]GridFrameRefit, 0, len(plans))
	for _, fp := range plans {
		minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, m := range fp.members {
			n, ok := posOf(m.ID)
			if !ok {
				continue
			}
			minX = math.Min(minX, n.X)
			minY = math.Min(minY, n.Y)
			maxX = math.Max(maxX, n.X+float64(n.Width))
			maxY = math.Max(maxY, n.Y+float64(n.Height))
		}
		if math.IsInf(minX, 1) {
			continue
		}
		x := roundCoord(minX - fp.padL)
		y := roundCoord(minY - fp.padT)
		w := int(math.Round(maxX - minX + fp.padL + fp.padR))
		h := int(math.Round(maxY - minY + fp.padT + fp.padB))
		if w < 1 {
			w = 1
		}
		if h < 1 {
			h = 1
		}
		cur := *fp.frame
		if cur.X == x && cur.Y == y && cur.Width == w && cur.Height == h {
			continue
		}
		cur.X, cur.Y = x, y
		cur.Width, cur.Height = w, h
		cur.UpdatedAt = now
		plan[cur.ID] = cur
		out = append(out, GridFrameRefit{
			NodeID: cur.ID, Title: cur.Title, X: cur.X, Y: cur.Y,
			Width: cur.Width, Height: cur.Height, Members: len(fp.members),
		})
	}
	return out
}

// frameMembersLocked 从分组框的 tags 里取回成员节点（groupTool 把成员 ID 追加
// 在 ["frame","project:<id>"] 之后）。已删除的成员直接跳过。
func (s *Store) frameMembersLocked(frame *Node, projectID string) []*Node {
	out := make([]*Node, 0, len(frame.Tags))
	seen := make(map[string]bool, len(frame.Tags))
	for _, tag := range frame.Tags {
		if tag == "" || seen[tag] {
			continue
		}
		n, ok := s.nodes[tag]
		if !ok || n.ID == frame.ID || n.ProjectID != projectID {
			continue
		}
		seen[tag] = true
		out = append(out, n)
	}
	return out
}

// normalizeGridMatrix 把行宽补成一致并做尺寸护栏。短行补空格子，超宽行决定列数。
func normalizeGridMatrix(in Matrix) ([][]string, int, int, error) {
	if len(in) == 0 {
		return nil, 0, 0, ErrMatrixEmpty
	}
	cols := 0
	for _, row := range in {
		if len(row) > cols {
			cols = len(row)
		}
	}
	if cols == 0 {
		return nil, 0, 0, ErrMatrixEmpty
	}
	rows := len(in)
	if rows > matrixMaxRows || cols > matrixMaxCols || rows*cols > matrixMaxCells {
		return nil, 0, 0, fmt.Errorf("%w: %d×%d 超出上限（%d 行 / %d 列 / %d 格）",
			ErrMatrixTooLarge, rows, cols, matrixMaxRows, matrixMaxCols, matrixMaxCells)
	}
	grid := make([][]string, rows)
	for r, row := range in {
		cells := make([]string, cols)
		for c := 0; c < cols; c++ {
			if c < len(row) {
				cells[c] = strings.TrimSpace(row[c])
			}
		}
		grid[r] = cells
	}
	return grid, rows, cols, nil
}

// normalizeGridAlign 统一对齐取值（start / center / end）。
func normalizeGridAlign(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "start", "left", "top", "flex-start":
		return "start", nil
	case "center", "middle", "centre":
		return "center", nil
	case "end", "right", "bottom", "flex-end":
		return "end", nil
	}
	return "", fmt.Errorf("%w: align=%q 只支持 start / center / end", ErrMatrixBadSpec, v)
}

// resolveGridToken 把 token 解析成候选项目里的一个节点。
// 返回 match 说明命中方式（alias/id/index/title/title_partial），供结果核对。
func resolveGridToken(token string, aliases map[string]string, candidates []*Node, byID map[string]*Node) (*Node, string, error) {
	if id, ok := aliases[token]; ok {
		if n, ok := byID[id]; ok {
			return n, "alias", nil
		}
		return nil, "", fmt.Errorf("%w: 别名 %q 指向的节点 %q 不在本项目", ErrMatrixRef, token, id)
	}
	if n, ok := byID[token]; ok {
		return n, "id", nil
	}
	if idx, err := strconv.Atoi(token); err == nil {
		if idx < 1 || idx > len(candidates) {
			return nil, "", fmt.Errorf("%w: 序号 %d 超出范围（本项目共 %d 个节点，序号从 1 开始）",
				ErrMatrixRef, idx, len(candidates))
		}
		return candidates[idx-1], "index", nil
	}
	var exact, folded, partial []*Node
	for _, n := range candidates {
		title := strings.TrimSpace(n.Title)
		if title == "" {
			continue
		}
		switch {
		case title == token:
			exact = append(exact, n)
		case strings.EqualFold(title, token):
			folded = append(folded, n)
		case strings.Contains(strings.ToLower(title), strings.ToLower(token)):
			partial = append(partial, n)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], "title", nil
	case len(exact) > 1:
		return nil, "", ambiguousGridToken(token, exact)
	case len(folded) == 1:
		return folded[0], "title", nil
	case len(folded) > 1:
		return nil, "", ambiguousGridToken(token, folded)
	case len(partial) == 1:
		return partial[0], "title_partial", nil
	case len(partial) > 1:
		return nil, "", ambiguousGridToken(token, partial)
	}
	return nil, "", fmt.Errorf("%w: %q 不是节点 ID / 序号 / 标题，也不是 aliases 别名；本项目节点：%s",
		ErrMatrixRef, token, describeGridCandidates(candidates, 12))
}

// ambiguousGridToken 生成「命中多个节点」的可自纠错误（附候选清单）。
func ambiguousGridToken(token string, hits []*Node) error {
	return fmt.Errorf("%w: %q 命中 %d 个节点（%s）；请改用节点 ID 或 aliases 别名",
		ErrMatrixAmbiguous, token, len(hits), describeGridCandidates(hits, 12))
}

// describeGridCandidates 拼「序号 标题 (ID)」清单，供错误信息与提示使用。
func describeGridCandidates(nodes []*Node, limit int) string {
	var sb strings.Builder
	for i, n := range nodes {
		if i >= limit {
			fmt.Fprintf(&sb, " …（共 %d 个）", len(nodes))
			break
		}
		if i > 0 {
			sb.WriteString("；")
		}
		title := strings.TrimSpace(n.Title)
		if title == "" {
			title = "（无标题）"
		}
		fmt.Fprintf(&sb, "%d. %s (%s)", i+1, title, n.ID)
	}
	if sb.Len() == 0 {
		return "（空）"
	}
	return sb.String()
}

// gridBounds 求节点集合的包围盒（宽高为 0 的节点也参与，避免框抖）。
func gridBounds(nodes []*Node, geom func(*Node) (x, y float64, w, h int)) (minX, minY, maxX, maxY float64) {
	minX, minY, maxX, maxY = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, n := range nodes {
		x, y, w, h := geom(n)
		minX = math.Min(minX, x)
		minY = math.Min(minY, y)
		maxX = math.Max(maxX, x+float64(w))
		maxY = math.Max(maxY, y+float64(h))
	}
	return minX, minY, maxX, maxY
}

// gridOverlapCount 统计「未引用节点」与矩阵落点重叠的张数（分组框不算落点，
// 它本来就包着成员，重叠是正常的）。只用来给 Agent 一条提示，不改任何坐标。
func gridOverlapCount(unplaced []GridNodeRef, byID map[string]*Node, plan map[string]Node) int {
	count := 0
	for _, u := range unplaced {
		n, ok := byID[u.NodeID]
		if !ok {
			continue
		}
		for _, p := range plan {
			if p.Kind == KindFrame || p.ID == n.ID {
				continue
			}
			if n.X < p.X+float64(p.Width) && p.X < n.X+float64(n.Width) &&
				n.Y < p.Y+float64(p.Height) && p.Y < n.Y+float64(n.Height) {
				count++
				break
			}
		}
	}
	return count
}

// spanExtent 返回一段连续格子（含内部间距）的总长度。
func spanExtent(sizes []float64, from, to int, gap float64) float64 {
	sum := 0.0
	for i := from; i <= to; i++ {
		sum += sizes[i]
	}
	return sum + gap*float64(to-from)
}

// alignOffset 返回节点在多余空间里的偏移（多余为负时按 0 处理）。
func alignOffset(align string, free float64) float64 {
	if free <= 0 {
		return 0
	}
	switch align {
	case "center":
		return free / 2
	case "end":
		return free
	}
	return 0
}

// roundCoord 抹掉浮点累加带来的尾数噪声（保留 2 位小数）。
func roundCoord(v float64) float64 {
	return math.Round(v*100) / 100
}
