// Package scan 负责文件系统侧的发现:解析 mcp.json,递归扫描 skill 目录。
//
// 只读不写,不碰库文件。所有返回的路径都绝对化 + Clean,便于上层做去重与展示。
package scan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"blackbear/internal/model"
	"blackbear/internal/skillmd"
)

// 扫描时跳过的目录名(按名字整段匹配,不做模糊)。
var skipDirs = map[string]struct{}{
	".git":         {},
	"node_modules": {},
	"bin":          {},
}

// 扫描 mcp.json 时产生的稳定错误码。
const (
	CodeMCPParseFailed     = "mcp.parse_failed"
	CodeMCPMissingID       = "mcp.id_missing"
	CodeMCPBadTransport    = "mcp.transport_invalid"
	CodeMCPDuplicateID     = "mcp.id_duplicate"
	CodeSkillFileReadError = "skill.read_failed"
)

// mcpFile 是 mcp.json 的标准形态:{"version":1,"servers":[...]}。
// 另外两种变体(顶层数组、servers 为 map)由 ParseMCPFile 单独处理,
// 所以 Servers 用 json.RawMessage 先接住,再按实际类型解码。
type mcpFile struct {
	Version int             `json:"version"`
	Servers json.RawMessage `json:"servers"`
}

// mcpEntry 是 servers 数组里单条的原始形态。
// Enabled 用 *bool 才能区分"没写"与"写了 false"。
type mcpEntry struct {
	ID        string            `json:"id"`
	Transport string            `json:"transport"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	URL       string            `json:"url"`
	Enabled   *bool             `json:"enabled"`
}

// ParseMCPFile 解析一个 mcp.json,返回其中的 server 列表与 issue 列表。
//
// 兼容三种形态:
//  1. {"version":1,"servers":[{...}]}
//  2. 顶层直接是数组 [{...}]
//  3. {"servers":{"<id>":{...}}}(id 从 map 键补)
//
// 单条缺 id、transport 非法只记 error issue 并跳过该条,不影响其他条。
// 文件读不到 / JSON 语法坏才是硬错误。
func ParseMCPFile(path string) ([]model.MCPServer, []model.Issue, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, fmt.Errorf("scan: mcp 文件路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, nil, fmt.Errorf("scan: 读取 %s 失败(检查文件是否存在与权限): %w", abs, err)
	}

	entries, issues, err := decodeMCPFile(raw, abs)
	if err != nil {
		return nil, issues, err
	}

	servers := make([]model.MCPServer, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))

	for i, e := range entries {
		id := strings.TrimSpace(e.ID)
		if id == "" {
			issues = append(issues, model.Issue{
				Level:   model.LevelError,
				Code:    CodeMCPMissingID,
				Message: fmt.Sprintf("%s 第 %d 条 server 缺少 id", filepath.Base(abs), i+1),
				Hint:    "给该条加 id: <kebab-case 唯一名>,否则无法引用与去重",
			})
			continue
		}

		transport := strings.TrimSpace(e.Transport)
		if transport == "" {
			// 没写 transport 时按有 command 判 stdio,有 url 判 http,减少无谓报错。
			if strings.TrimSpace(e.URL) != "" {
				transport = model.TransportHTTP
			} else {
				transport = model.TransportStdio
			}
		}
		if !model.ValidTransport(transport) {
			issues = append(issues, model.Issue{
				Level:   model.LevelError,
				Code:    CodeMCPBadTransport,
				Message: fmt.Sprintf("%s 中 %q 的 transport %q 非法", filepath.Base(abs), id, e.Transport),
				Hint:    "transport 只能是 stdio / http / streamable-http / sse",
			})
			continue
		}

		key := strings.ToLower(id)
		if _, dup := seen[key]; dup {
			issues = append(issues, model.Issue{
				Level:   model.LevelError,
				Code:    CodeMCPDuplicateID,
				Message: fmt.Sprintf("%s 中 id %q 重复,后一条已忽略", filepath.Base(abs), id),
				Hint:    "同文件内 id 必须唯一",
			})
			seen[key] = struct{}{}
			continue
		}
		seen[key] = struct{}{}

		servers = append(servers, model.MCPServer{
			ID:         id,
			Transport:  transport,
			Command:    strings.TrimSpace(e.Command),
			Args:       e.Args,
			Env:        e.Env,
			URL:        strings.TrimSpace(e.URL),
			Enabled:    e.Enabled,
			SourceFile: abs,
			SourceKind: model.SourceKindFile,
		})
	}

	return servers, issues, nil
}

// decodeMCPFile 把文件内容解成统一的一串 entry,顺序稳定。
func decodeMCPFile(raw []byte, abs string) ([]mcpEntry, []model.Issue, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, []model.Issue{{
			Level:   model.LevelError,
			Code:    CodeMCPParseFailed,
			Message: fmt.Sprintf("%s 是空文件", filepath.Base(abs)),
			Hint:    `填入 {"version":1,"servers":[...]} 或删除该空文件`,
		}}, nil
	}

	// 变体 2:顶层直接是数组。
	if strings.HasPrefix(trimmed, "[") {
		var arr []mcpEntry
		if err := json.Unmarshal(raw, &arr); err != nil {
			return nil, nil, fmt.Errorf("scan: 解析 %s 失败(顶层数组不是合法 JSON): %w", abs, err)
		}
		return arr, nil, nil
	}

	var file mcpFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, nil, fmt.Errorf("scan: 解析 %s 失败(该文件需是合法 JSON): %w", abs, err)
	}

	servers := strings.TrimSpace(string(file.Servers))
	if servers == "" || servers == "null" {
		return nil, nil, nil
	}

	// 变体 3:servers 是 map<id, obj>。
	if strings.HasPrefix(servers, "{") {
		var m map[string]mcpEntry
		if err := json.Unmarshal(file.Servers, &m); err != nil {
			return nil, nil, fmt.Errorf("scan: 解析 %s 的 servers(map 形态)失败: %w", abs, err)
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys) // map 迭代无序,排序保证结果稳定可测

		out := make([]mcpEntry, 0, len(keys))
		for _, k := range keys {
			e := m[k]
			if strings.TrimSpace(e.ID) == "" {
				e.ID = k // map 键补 id
			}
			out = append(out, e)
		}
		return out, nil, nil
	}

	// 变体 1:标准数组。
	var arr []mcpEntry
	if err := json.Unmarshal(file.Servers, &arr); err != nil {
		return nil, nil, fmt.Errorf("scan: 解析 %s 的 servers(数组形态)失败: %w", abs, err)
	}
	return arr, nil, nil
}

// ScanSkillRoot 递归扫描 root 找 SKILL.md 与 *.skill.md。
//
// 规则(见 SPEC 5.3):深度超过 maxDepth 即停;跳过 .git / node_modules / bin;
// 返回的 Path / Root 绝对化 + Clean;symbolic link 不跟随(Windows 下直接忽略)。
// maxDepth <= 0 时按 config 缺省 6 处理。
func ScanSkillRoot(root string, maxDepth int) ([]model.Skill, error) {
	if maxDepth <= 0 {
		maxDepth = 6
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("scan: skill 根目录 %q 无法绝对化: %w", root, err)
	}
	absRoot = filepath.Clean(absRoot)

	st, err := os.Stat(absRoot)
	if err != nil {
		return nil, fmt.Errorf("scan: skill 根目录 %s 不可用(检查是否存在与权限): %w", absRoot, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("scan: %s 不是目录,skill 根必须是目录", absRoot)
	}

	var skills []model.Skill
	err = walkSkills(absRoot, absRoot, 0, maxDepth, &skills)
	if err != nil {
		return nil, err
	}
	sortSkills(skills)
	return skills, nil
}

// walkSkills 深度优先遍历。depth 以 root 为 0,子目录为 1。
func walkSkills(absRoot, dir string, depth, maxDepth int, out *[]model.Skill) error {
	if depth > maxDepth {
		return nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		// 单个子目录读不动(权限/被占用)不该让整次扫描失败,跳过它。
		if dir == absRoot {
			return fmt.Errorf("scan: 读取 skill 根目录 %s 失败: %w", dir, err)
		}
		return nil
	}

	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(dir, name)

		// 符号链接一律不跟随,避免环与越界。
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}

		if e.IsDir() {
			if _, skip := skipDirs[strings.ToLower(name)]; skip {
				continue
			}
			if err := walkSkills(absRoot, full, depth+1, maxDepth, out); err != nil {
				return err
			}
			continue
		}

		if !isSkillFile(name) {
			continue
		}

		// id 取"包含 SKILL.md 的那一级目录名";若文件就叫 SKILL.md 或有 *.skill.md
		// 形态,父目录就是 skill 目录。
		id := skillmd.NormalizeID(filepath.Base(dir))
		sk, err := skillmd.ParseFile(filepath.Clean(full), absRoot, id)
		if err != nil {
			*out = append(*out, model.Skill{
				ID:   id,
				Path: filepath.Clean(full),
				Root: absRoot,
				Issues: []model.Issue{{
					Level:   model.LevelError,
					Code:    CodeSkillFileReadError,
					Message: fmt.Sprintf("读取 %s 失败:%v", filepath.Clean(full), err),
					Hint:    "检查文件权限,或该文件是否被其他进程占用",
				}},
			})
			continue
		}
		*out = append(*out, sk)
	}
	return nil
}

// isSkillFile 判定文件名是否算 SKILL 文件:精确 SKILL.md(大小写不敏感),
// 或以 .skill.md 结尾。
func isSkillFile(name string) bool {
	lower := strings.ToLower(name)
	if lower == "skill.md" {
		return true
	}
	return strings.HasSuffix(lower, ".skill.md")
}

// sortSkills 按 Path 排序,让扫描结果稳定可断言。
func sortSkills(skills []model.Skill) {
	sort.SliceStable(skills, func(i, j int) bool {
		return skills[i].Path < skills[j].Path
	})
}
