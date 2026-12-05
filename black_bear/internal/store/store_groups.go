package store

// 本文件是 v1.3 的增量能力：配置组（groups）持久化、单条 MCP 入库/合并进 mcp.json，
// 以及把某个组导出成一份 mcp.json。库文件结构向后兼容：老库没有 groups 字段也能读。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"blackbear/internal/model"
)

// ListGroups 返回库里的全部配置组（已按 id 排序）。
func (s *Store) ListGroups() ([]model.Group, error) {
	lib, err := s.Load()
	if err != nil {
		return nil, err
	}
	out := make([]model.Group, 0, len(lib.Groups))
	for _, g := range lib.Groups {
		g.Members = append([]string(nil), g.Members...)
		out = append(out, g)
	}
	return out, nil
}

// UpsertGroup 新增或覆盖一个配置组；按 id（大小写不敏感）匹配。
func (s *Store) UpsertGroup(g model.Group) error {
	g.ID = strings.TrimSpace(g.ID)
	if !model.ValidGroupID(g.ID) {
		return fmt.Errorf("store: 组 id %q 不合法（只允许 1..32 位小写字母、数字、- 与 _）", g.ID)
	}
	if strings.TrimSpace(g.Name) == "" {
		g.Name = g.ID
	}

	members := make([]string, 0, len(g.Members))
	seen := make(map[string]struct{}, len(g.Members))
	for _, m := range g.Members {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		key := strings.ToLower(m)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		members = append(members, m)
	}
	g.Members = members

	lib, err := s.Load()
	if err != nil {
		return err
	}
	idx := -1
	for i, item := range lib.Groups {
		if strings.EqualFold(item.ID, g.ID) {
			idx = i
			break
		}
	}
	if idx >= 0 {
		lib.Groups[idx] = g
	} else {
		lib.Groups = append(lib.Groups, g)
	}
	return s.save(lib)
}

// DeleteGroup 删除一个配置组（不存在时返回明确错误）。
func (s *Store) DeleteGroup(id string) error {
	lib, err := s.Load()
	if err != nil {
		return err
	}
	for i, item := range lib.Groups {
		if strings.EqualFold(item.ID, id) {
			lib.Groups = append(lib.Groups[:i], lib.Groups[i+1:]...)
			return s.save(lib)
		}
	}
	return fmt.Errorf("store: 库里没有 id 为 %q 的配置组", id)
}

// AddMCPServerToLibrary 把一条 MCP 写进自建库；同 id 已存在时覆盖并返回 updated=true。
func (s *Store) AddMCPServerToLibrary(srv model.MCPServer) (updated bool, err error) {
	if err := validateServerForWrite(srv); err != nil {
		return false, err
	}

	lib, err := s.Load()
	if err != nil {
		return false, err
	}
	for i, item := range lib.MCPServers {
		if strings.EqualFold(item.ID, srv.ID) {
			lib.MCPServers[i] = srv
			return true, s.save(lib)
		}
	}
	lib.MCPServers = append(lib.MCPServers, srv)
	return false, s.save(lib)
}

// MergeMCPServerToFile 把一条 MCP 合并进目标 mcp.json：同 id 覆盖，其余条目保留；
// 写前备份目标文件。目标不存在时按 {"version":1,"servers":[...]} 新建。
//
// 合并是"外科手术式"的：只动匹配到的那一条（或追加一条），文件里其它一切
// —— 别的条目、本工具不认识的字段（headers、type……）、顶层额外的键、
// 数组还是 map 的形态 —— 都按原始 JSON 原样保留。表单里承诺的是"其余条目不动"，
// 先把整份配置解析成结构体再写回去是做不到这一点的（不认识的字段会全丢）。
func (s *Store) MergeMCPServerToFile(srv model.MCPServer, path string) (updated bool, err error) {
	if err := validateServerForWrite(srv); err != nil {
		return false, err
	}
	abs, err := absPath(path, "目标路径")
	if err != nil {
		return false, err
	}

	raw, readErr := os.ReadFile(abs)
	var out []byte
	switch {
	case readErr != nil && !os.IsNotExist(readErr):
		return false, fmt.Errorf("store: 读取目标文件 %s 失败: %w", abs, readErr)
	case readErr != nil || len(bytes.TrimSpace(raw)) == 0:
		// 目标不存在（或是个空文件）：按规范形态新建。
		out, err = marshalMCPFile([]model.MCPServer{srv})
	default:
		out, updated, err = mergeIntoMCPFile(raw, srv, abs)
	}
	if err != nil {
		return false, err
	}
	if err := s.writeFileWithBackup(abs, out); err != nil {
		return false, err
	}
	return updated, nil
}

// mergeIntoMCPFile 把 srv 合并进 raw（目标文件的现有内容），返回新的文件内容与
// "是否覆盖了已有条目"。
func mergeIntoMCPFile(raw []byte, srv model.MCPServer, abs string) ([]byte, bool, error) {
	entry, err := json.Marshal(srv)
	if err != nil {
		return nil, false, fmt.Errorf("store: 序列化 MCP %q 失败: %w", srv.ID, err)
	}
	badFile := func(err error) error {
		return fmt.Errorf("store: 解析目标文件 %s 失败（需是合法 JSON）: %w", abs, err)
	}

	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("[")) {
		// 变体：顶层直接是数组。
		var arr []json.RawMessage
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return nil, false, badFile(err)
		}
		if err := checkEntries(arr); err != nil {
			return nil, false, badFile(err)
		}
		merged, updated := replaceInArray(arr, entry, srv.ID)
		out, err := json.MarshalIndent(merged, "", "  ")
		if err != nil {
			return nil, false, badFile(err)
		}
		return append(out, '\n'), updated, nil
	}

	top, err := decodeOrdered(trimmed)
	if err != nil {
		return nil, false, badFile(err)
	}

	index := -1
	for i, f := range top {
		if strings.EqualFold(f.Key, "servers") {
			index = i
			break
		}
	}
	if index < 0 {
		// 文件里还没有 servers：追加一个规范数组，其余顶层键不动。
		top = append(top, objectField{Key: "servers"})
		index = len(top) - 1
	}

	value := bytes.TrimSpace(top[index].Value)
	var merged []byte
	var updated bool
	switch {
	case len(value) == 0 || bytes.Equal(value, []byte("null")):
		merged, updated = []byte("["+string(entry)+"]"), false
	case bytes.HasPrefix(value, []byte("[")):
		var arr []json.RawMessage
		if err := json.Unmarshal(value, &arr); err != nil {
			return nil, false, badFile(err)
		}
		if err := checkEntries(arr); err != nil {
			return nil, false, badFile(err)
		}
		list, found := replaceInArray(arr, entry, srv.ID)
		updated = found
		if merged, err = json.Marshal(list); err != nil {
			return nil, false, badFile(err)
		}
	case bytes.HasPrefix(value, []byte("{")):
		// 变体：servers 是 map<id, obj>。
		obj, err := decodeOrdered(value)
		if err != nil {
			return nil, false, badFile(err)
		}
		for _, f := range obj {
			if !isObjectOrNull(f.Value) {
				return nil, false, badFile(fmt.Errorf("servers[%q] 不是对象", f.Key))
			}
		}
		m, found := replaceInMap(obj, entry, srv.ID)
		updated = found
		if merged, err = json.Marshal(m); err != nil {
			return nil, false, badFile(err)
		}
	default:
		return nil, false, fmt.Errorf("store: %s 的 servers 既不是数组也不是对象，无法合并", abs)
	}
	top[index].Value = merged

	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return nil, false, badFile(err)
	}
	return append(out, '\n'), updated, nil
}

// checkEntries 要求数组里每一项都是对象（或 null，扫描器同样容忍它）。
//
// 合并的底线是"扫描器读不懂的文件就不改写"：混着数字、字符串的 servers 连
// scan.ParseMCPFile 都过不了，把它原样写回去等于留下一份谁都读不了的配置。
func checkEntries(arr []json.RawMessage) error {
	for i, item := range arr {
		if !isObjectOrNull(item) {
			return fmt.Errorf("servers 第 %d 项不是对象", i+1)
		}
	}
	return nil
}

func isObjectOrNull(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return bytes.HasPrefix(trimmed, []byte("{")) || bytes.Equal(trimmed, []byte("null"))
}

// replaceInArray 在数组形态的条目列表里合并：第一个同 id 的条目换成 entry，
// 都不匹配则追加。其余条目按原始 JSON 原样带过去。
func replaceInArray(arr []json.RawMessage, entry []byte, id string) ([]json.RawMessage, bool) {
	out := make([]json.RawMessage, 0, len(arr)+1)
	updated := false
	for _, item := range arr {
		if !updated && strings.EqualFold(entryID(item, ""), id) {
			out = append(out, entry)
			updated = true
			continue
		}
		out = append(out, item)
	}
	if !updated {
		out = append(out, entry)
	}
	return out, updated
}

// replaceInMap 在 map 形态（id → 条目）里合并：键或条目自己写的 id 匹配即视为同一条。
func replaceInMap(obj orderedObject, entry []byte, id string) (orderedObject, bool) {
	out := make(orderedObject, 0, len(obj)+1)
	updated := false
	for _, f := range obj {
		if !updated && strings.EqualFold(entryID(f.Value, f.Key), id) {
			out = append(out, objectField{Key: f.Key, Value: entry})
			updated = true
			continue
		}
		out = append(out, f)
	}
	if !updated {
		out = append(out, objectField{Key: id, Value: entry})
	}
	return out, updated
}

// entryID 取条目自己写的 id；没写时用 fallback（map 形态下 id 在键上）。
func entryID(raw []byte, fallback string) string {
	var e struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return fallback
	}
	if id := strings.TrimSpace(e.ID); id != "" {
		return id
	}
	return fallback
}

// objectField 是 JSON 对象里的一个键值对，Value 保持原始 JSON。
type objectField struct {
	Key   string
	Value json.RawMessage
}

// orderedObject 是保持键顺序的 JSON 对象。标准库的 map 会按键名排序，
// 重写用户的 mcp.json 时会把原有顺序打乱，diff 里全是噪声。
type orderedObject []objectField

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := json.Marshal(f.Key)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(f.Value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// decodeOrdered 把 JSON 对象解成保持顺序的字段列表，值一律留作原始 JSON。
func decodeOrdered(raw []byte) (orderedObject, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("不是 JSON 对象")
	}

	var out orderedObject
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("对象的键不是字符串")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		out = append(out, objectField{Key: key, Value: value})
	}
	return out, nil
}

// ExportGroupMCP 把某个配置组的成员导出成一份 mcp.json（成员必须是库里的 id）。
func (s *Store) ExportGroupMCP(id, path string) (int, error) {
	lib, err := s.Load()
	if err != nil {
		return 0, err
	}

	var group *model.Group
	for i := range lib.Groups {
		if strings.EqualFold(lib.Groups[i].ID, id) {
			group = &lib.Groups[i]
			break
		}
	}
	if group == nil {
		return 0, fmt.Errorf("store: 库里没有 id 为 %q 的配置组", id)
	}

	byID := make(map[string]model.MCPServer, len(lib.MCPServers))
	for _, item := range lib.MCPServers {
		byID[strings.ToLower(item.ID)] = item
	}

	servers := make([]model.MCPServer, 0, len(group.Members))
	for _, member := range group.Members {
		item, ok := byID[strings.ToLower(member)]
		if !ok {
			return 0, fmt.Errorf("store: 配置组 %q 的成员 %q 不在库里（先导入该 MCP）", group.ID, member)
		}
		servers = append(servers, item)
	}

	abs, err := absPath(path, "导出路径")
	if err != nil {
		return 0, err
	}
	raw, err := marshalMCPFile(servers)
	if err != nil {
		return 0, err
	}
	if err := s.writeFileWithBackup(abs, raw); err != nil {
		return 0, err
	}
	return len(servers), nil
}

// validateServerForWrite 是写库/写盘前的最小校验；错误码面向自纠。
func validateServerForWrite(srv model.MCPServer) error {
	if strings.TrimSpace(srv.ID) == "" {
		return fmt.Errorf("id 不能为空")
	}
	transport := strings.TrimSpace(srv.Transport)
	if !model.ValidTransport(transport) {
		return fmt.Errorf("transport %q 不合法（stdio / http / streamable-http / sse）", srv.Transport)
	}
	if transport == model.TransportStdio && strings.TrimSpace(srv.Command) == "" {
		return fmt.Errorf("stdio 传输必须填 command")
	}
	if transport != model.TransportStdio && strings.TrimSpace(srv.URL) == "" {
		return fmt.Errorf("%s 传输必须填 url", transport)
	}
	return nil
}
