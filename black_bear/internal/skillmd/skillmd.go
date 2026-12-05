// Package skillmd 解析 SKILL.md 的 YAML frontmatter 并做校验。
//
// 刻意不引入 YAML 库:frontmatter 只支持 `key: value` 平铺写法(可带引号、可带行尾注释),
// 嵌套与多行块标量不解析,遇到 `|` / `>` 只记 info issue。这样解析结果可预期,
// 也避免多一个第三方依赖。
package skillmd

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"blackbear/internal/model"
)

// 稳定错误码:已对外发布,不要改字面值。
const (
	CodeNameMissing        = "skill.name_missing"
	CodeDescriptionMissing = "skill.description_missing"
	CodeDescriptionLong    = "skill.description_long"
	CodeIDMismatch         = "skill.id_mismatch"
	CodeBodyEmpty          = "skill.body_empty"
	CodeBOM                = "skill.bom"

	// 仅本包内部使用的辅助码(不属于 SPEC 那 6 个稳定码,只在 issue 列表里出现)。
	codeNoFrontmatter = "skill.frontmatter_missing"
	codeUnknownKey    = "skill.frontmatter_unknown_key"
	codeBlockScalar   = "skill.frontmatter_block_scalar"

	// MaxDescriptionRunes 是 description 的建议上限,超过记 warn。
	MaxDescriptionRunes = 500
	// MinBodyRunes 是正文的建议下限,低于记 warn。
	MinBodyRunes = 20
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// HasBOM 报告 src 是否以 UTF-8 BOM 开头。
func HasBOM(src []byte) bool {
	return bytes.HasPrefix(src, utf8BOM)
}

// ParseSkill 解析 SKILL.md 内容,返回 frontmatter 里的 name / description 与正文 body。
//
// 行为约定(见 SPEC 5.2):
//   - 必须以 `---` 行开头;向下找闭合 `---`;
//   - 中间逐行 `key: value`,只认 name / description,其余键记 info;
//   - 支持 `"..."` / `'...'` 包裹(去引号、还原 `\"`),支持行尾 `  #` 注释;
//   - 无 frontmatter 时给 error 级 issue 而**不**返回硬错误,便于列表继续跑。
//
// 因此 err 恒为 nil,保留返回值只为签名稳定与将来扩展。
func ParseSkill(src []byte) (name, description, body string, issues []model.Issue, err error) {
	text := string(src)
	if HasBOM(src) {
		text = string(bytes.TrimPrefix(src, utf8BOM))
		issues = append(issues, model.Issue{
			Level:   model.LevelWarn,
			Code:    CodeBOM,
			Message: "文件带 UTF-8 BOM,部分工具会把 BOM 当成内容首字符",
			Hint:    "用不带 BOM 的 UTF-8 重新保存该文件",
		})
	}

	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		issues = append(issues, model.Issue{
			Level:   model.LevelError,
			Code:    codeNoFrontmatter,
			Message: "文件不以 --- 开头,缺少 frontmatter,无法读取 name/description",
			Hint:    "在文件首行加 ---,随后写 name: 与 description:,再以 --- 闭合",
		})
		return "", "", normalized, issues, nil
	}

	// 找闭合 ---。
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		issues = append(issues, model.Issue{
			Level:   model.LevelError,
			Code:    codeNoFrontmatter,
			Message: "frontmatter 缺少闭合的 --- 行",
			Hint:    "补一行单独的 --- 结束 frontmatter",
		})
		return "", "", normalized, issues, nil
	}

	for i := 1; i < closeIdx; i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		key, value, ok := splitKeyValue(trimmed)
		if !ok {
			issues = append(issues, model.Issue{
				Level:   model.LevelInfo,
				Code:    codeUnknownKey,
				Message: fmt.Sprintf("frontmatter 第 %d 行不是 key: value 形式,已忽略", i+1),
			})
			continue
		}

		// 块标量(| 或 >)不解析,只提示。
		if strings.HasPrefix(value, "|") || strings.HasPrefix(value, ">") {
			issues = append(issues, model.Issue{
				Level:   model.LevelInfo,
				Code:    codeBlockScalar,
				Message: fmt.Sprintf("字段 %q 使用了块标量(| 或 >),本工具不解析多行值,已按空值处理", key),
				Hint:    "改用单行值或用引号包裹",
			})
			value = ""
		}

		switch key {
		case "name":
			name = unquote(value)
		case "description":
			description = unquote(value)
		default:
			issues = append(issues, model.Issue{
				Level:   model.LevelInfo,
				Code:    codeUnknownKey,
				Message: fmt.Sprintf("frontmatter 字段 %q 不是标准字段,已忽略(只认 name 与 description)", key),
			})
		}
	}

	body = strings.Join(lines[closeIdx+1:], "\n")
	return name, description, body, issues, nil
}

// splitKeyValue 把 "key: value" 拆成两半。找不到冒号时 ok=false。
func splitKeyValue(line string) (key, value string, ok bool) {
	idx := strings.Index(line, ":")
	if idx < 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:idx])
	if key == "" {
		return "", "", false
	}
	return key, strings.TrimSpace(line[idx+1:]), true
}

// unquote 去掉包裹引号、剥掉行尾 `  #` 注释,并还原双引号里的 \"。
func unquote(v string) string {
	v = strings.TrimSpace(v)

	// 单引号与双引号包裹:去引号后不再把 # 当注释,因为引号内是字面值。
	if n := len(v); n >= 2 {
		if (v[0] == '"' && v[n-1] == '"') || (v[0] == '\'' && v[n-1] == '\'') {
			inner := v[1 : n-1]
			if v[0] == '"' {
				inner = strings.ReplaceAll(inner, `\"`, `"`)
			}
			return strings.TrimSpace(inner)
		}
	}

	// 行尾注释:两个空格(或制表符)之后跟 #。单个空格后的 # 视为值的一部分。
	for _, sep := range []string{"  #", "\t#"} {
		if i := strings.Index(v, sep); i >= 0 {
			v = strings.TrimSpace(v[:i])
			break
		}
	}

	// 未闭合引号:值以引号开头但没闭合时,仍去掉前导引号,避免把引号带进 name。
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) && len(v) >= 2 {
		v = v[1 : len(v)-1]
	}
	return strings.TrimSpace(v)
}

// NormalizeID 把任意名字归一为小写 kebab(目录 id 的规范形态):
// 大写转小写,空白与下划线转 `-`,只保留字母数字与 `-`,合并重复连字符并去首尾连字符。
func NormalizeID(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r == ' ' || r == '_' || r == '\t' || r == '\n' || r == '-':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
			prevDash = false
		default:
			// 标点等非法字符直接丢弃。
		}
	}
	out := strings.Trim(b.String(), "-")
	return out
}

// Validate 对一条 Skill 做规则校验,返回 issue 列表(可能为空)。
// 规则与码见 SPEC 5.2。BOM 以文件实测为准:Path 可读时读一次文件来判定,
// Path 为空或读不到就跳过——纯内存无法再判定。
//
// 手里已经有文件内容时不必走这里:ParseFile 会把解析阶段的 BOM 结论直接
// 交给 validate,不会为了校验再读一遍。
func Validate(sk model.Skill) []model.Issue {
	hasBOM := false
	if sk.Path != "" {
		if raw, err := os.ReadFile(sk.Path); err == nil {
			hasBOM = HasBOM(raw)
		}
	}
	return validate(sk, hasBOM)
}

// validate 是校验的纯函数部分;hasBOM 由调用方给,校验阶段自己不碰文件。
func validate(sk model.Skill, hasBOM bool) []model.Issue {
	var issues []model.Issue

	if strings.TrimSpace(sk.Name) == "" {
		issues = append(issues, model.Issue{
			Level:   model.LevelError,
			Code:    CodeNameMissing,
			Message: "frontmatter 缺少 name,agent 无法按名字引用这个 skill",
			Hint:    "在 frontmatter 里补 name: <kebab-case 名称>",
		})
	}

	if strings.TrimSpace(sk.Description) == "" {
		issues = append(issues, model.Issue{
			Level:   model.LevelError,
			Code:    CodeDescriptionMissing,
			Message: "frontmatter 缺少 description,模型无法判断何时该用这个 skill",
			Hint:    "补一句 description:,说明这个 skill 解决什么问题、什么时候该用",
		})
	} else if utf8.RuneCountInString(sk.Description) > MaxDescriptionRunes {
		issues = append(issues, model.Issue{
			Level:   model.LevelWarn,
			Code:    CodeDescriptionLong,
			Message: fmt.Sprintf("description 长度 %d 字符,超过建议上限 %d", utf8.RuneCountInString(sk.Description), MaxDescriptionRunes),
			Hint:    "把细节移到正文,description 只留一句触发条件",
		})
	}

	if strings.TrimSpace(sk.Name) != "" && strings.TrimSpace(sk.ID) != "" {
		if want := NormalizeID(sk.Name); want != sk.ID {
			issues = append(issues, model.Issue{
				Level:   model.LevelWarn,
				Code:    CodeIDMismatch,
				Message: fmt.Sprintf("目录名 %q 与归一化后的 name %q 不一致", sk.ID, want),
				Hint:    "把目录改名为 " + want + ",或把 frontmatter 的 name 改成与目录一致",
			})
		}
	}

	if utf8.RuneCountInString(strings.TrimSpace(sk.Body)) < MinBodyRunes {
		issues = append(issues, model.Issue{
			Level:   model.LevelWarn,
			Code:    CodeBodyEmpty,
			Message: fmt.Sprintf("正文少于 %d 字符,agent 拿到它几乎得不到可用信息", MinBodyRunes),
			Hint:    "在 frontmatter 下方补操作步骤、命令示例与注意事项",
		})
	}

	if hasBOM {
		issues = append(issues, model.Issue{
			Level:   model.LevelWarn,
			Code:    CodeBOM,
			Message: "文件带 UTF-8 BOM,部分工具会把 BOM 当成内容首字符",
			Hint:    "用不带 BOM 的 UTF-8 重新保存该文件",
		})
	}

	return issues
}

// ParseFile 读文件并解析 + 校验,一次性产出可直接入列表的 model.Skill。
// BOM 由文件内容实测,id 由调用方给的目录名归一。整个函数只读一次盘。
func ParseFile(path, root, id string) (model.Skill, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return model.Skill{}, fmt.Errorf("skillmd: 读取 %s 失败(检查路径与权限): %w", path, err)
	}

	name, description, body, parseIssues, _ := ParseSkill(raw)
	sk := model.Skill{
		ID:          id,
		Name:        name,
		Description: description,
		Path:        path,
		Root:        root,
		Size:        int64(len(raw)),
		Body:        body,
	}
	if st, err := os.Stat(path); err == nil {
		sk.ModifiedUnix = st.ModTime().Unix()
	}

	// BOM 已经由 ParseSkill 就同一份字节报过(在 parseIssues 里),这里传 false:
	// 扫描几百个 skill 时,校验阶段再各读一遍就是双倍 I/O。
	sk.Issues = append(sk.Issues, parseIssues...)
	sk.Issues = append(sk.Issues, validate(sk, false)...)
	return sk, nil
}

// ReadBody 读一个 SKILL.md 并只返回 frontmatter 下方的正文,不校验。
// 给"按需取正文"的调用方用(搜索、分页读):这些场景只要正文,不必为每个文件
// 再跑一遍规则校验。
func ReadBody(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("skillmd: 读取 %s 失败(检查路径与权限): %w", path, err)
	}
	_, _, body, _, _ := ParseSkill(raw)
	return body, nil
}
