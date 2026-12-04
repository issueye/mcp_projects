package store

// 本文件是 v1.3 的增量能力：配置组（groups）持久化、单条 MCP 入队/写盘，
// 以及把某个组导出成一份 mcp.json。库文件结构向后兼容：老库没有 groups 字段也能读。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"blackbear/internal/config"
	"blackbear/internal/model"
	"blackbear/internal/scan"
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
	srv.SourceFile = ""
	srv.SourceKind = model.SourceKindLibrary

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
// 写前备份目标文件，写后保持 {"version":1,"servers":[...]} 的规范形态。
func (s *Store) MergeMCPServerToFile(srv model.MCPServer, path string) (updated bool, err error) {
	if err := validateServerForWrite(srv); err != nil {
		return false, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, fmt.Errorf("store: 目标路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	servers := []model.MCPServer{}
	if _, statErr := os.Stat(abs); statErr == nil {
		parsed, _, parseErr := scan.ParseMCPFile(abs)
		if parseErr != nil {
			return false, parseErr
		}
		servers = parsed
	} else if !os.IsNotExist(statErr) {
		return false, fmt.Errorf("store: 读取目标文件 %s 失败: %w", abs, statErr)
	}

	merged := make([]model.MCPServer, 0, len(servers)+1)
	found := false
	for _, item := range servers {
		item.SourceFile = ""
		item.SourceKind = ""
		if strings.EqualFold(item.ID, srv.ID) {
			merged = append(merged, srv)
			found = true
			continue
		}
		merged = append(merged, item)
	}
	if !found {
		merged = append(merged, srv)
	}

	out := struct {
		Version int               `json:"version"`
		Servers []model.MCPServer `json:"servers"`
	}{Version: Version, Servers: merged}

	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return false, fmt.Errorf("store: 序列化 mcp.json 失败: %w", err)
	}
	raw = append(raw, '\n')

	if err := s.backupExisting(abs); err != nil {
		return false, err
	}
	if err := config.WriteFileAtomic(abs, raw); err != nil {
		return false, fmt.Errorf("store: 写入 %s 失败: %w", abs, err)
	}
	return found, nil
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
		item.SourceFile = ""
		item.SourceKind = ""
		servers = append(servers, item)
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, fmt.Errorf("store: 导出路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	out := struct {
		Version int               `json:"version"`
		Servers []model.MCPServer `json:"servers"`
	}{Version: Version, Servers: servers}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return 0, fmt.Errorf("store: 序列化导出内容失败: %w", err)
	}
	raw = append(raw, '\n')

	if err := s.backupExisting(abs); err != nil {
		return 0, err
	}
	if err := config.WriteFileAtomic(abs, raw); err != nil {
		return 0, fmt.Errorf("store: 写入导出文件 %s 失败: %w", abs, err)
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
