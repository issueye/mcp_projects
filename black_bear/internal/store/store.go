// Package store 维护 black_bear 自建库 library.json,以及 MCP / SKILL 的导入导出。
//
// 库文件布局:<data>/library.json + <data>/skills/<id>/SKILL.md。
// 所有写操作都是"先备份旧文件 → 原子写新文件",失败可回退。
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"blackbear/internal/config"
	"blackbear/internal/model"
	"blackbear/internal/scan"
	"blackbear/internal/skillmd"
)

const (
	// FileName 是库文件名。
	FileName = "library.json"
	// Version 是库文件版本号。
	Version = 1
	// SkillsDirName 是库内 skill 实体所在子目录名。
	SkillsDirName = "skills"
	// BakStampLayout 是备份文件时间戳格式。
	BakStampLayout = "20060102-150405"
)

// Library 是 library.json 的内存形态。
type Library struct {
	Version    int               `json:"version"`
	MCPServers []model.MCPServer `json:"mcpServers"`
	Skills     []LibrarySkill    `json:"skills"`
	Groups     []model.Group     `json:"groups,omitempty"`
	// 下面两个字段不入库,记录最近一次操作的元信息供 UI 显示。
	UpdatedUnix int64 `json:"updatedUnix,omitempty"`
}

// LibrarySkill 是库里的 skill 条目:只存元信息 + 相对路径,正文在 <data>/skills/<id>/SKILL.md。
type LibrarySkill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	RelPath     string `json:"relPath"`
}

// Store 是一个绑定到具体数据目录的库句柄。零值不可用,请用 Open。
type Store struct {
	dir  string
	path string
}

// Open 绑定数据目录,并确保 skills 子目录存在。不读文件内容(Load 才读)。
func Open(dir string) (*Store, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("store: 数据目录 %q 无法绝对化: %w", dir, err)
	}
	abs = filepath.Clean(abs)
	if err := os.MkdirAll(filepath.Join(abs, SkillsDirName), 0o755); err != nil {
		return nil, fmt.Errorf("store: 创建数据目录 %s 失败(检查权限): %w", abs, err)
	}
	return &Store{dir: abs, path: filepath.Join(abs, FileName)}, nil
}

// Dir 返回数据目录绝对路径。
func (s *Store) Dir() string { return s.dir }

// Path 返回 library.json 绝对路径。
func (s *Store) Path() string { return s.path }

// Load 读取 library.json。文件不存在时返回空库且不报错。
// 文件存在但 JSON 坏 / 无权限时返回带路径的错误。
func (s *Store) Load() (*Library, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Library{Version: Version, MCPServers: []model.MCPServer{}, Skills: []LibrarySkill{}}, nil
		}
		return nil, fmt.Errorf("store: 读取库文件 %s 失败(检查权限或是否被占用): %w", s.path, err)
	}

	lib := Library{}
	if err := json.Unmarshal(raw, &lib); err != nil {
		return nil, fmt.Errorf("store: 解析库文件 %s 失败(需是合法 JSON,可移到一边让程序重建): %w", s.path, err)
	}
	if lib.Version == 0 {
		lib.Version = Version
	}
	s.normalize(&lib) // 清掉运行时字段,库文件不该带它们
	return &lib, nil
}

// save 原子写库文件,并先备份旧文件。
func (s *Store) save(lib *Library) error {
	lib.Version = Version
	lib.UpdatedUnix = time.Now().Unix()
	s.normalize(lib)

	raw, err := json.MarshalIndent(lib, "", "  ")
	if err != nil {
		return fmt.Errorf("store: 序列化库失败: %w", err)
	}
	raw = append(raw, '\n')

	if err := s.backupExisting(s.path); err != nil {
		return err
	}
	if err := config.WriteFileAtomic(s.path, raw); err != nil {
		return fmt.Errorf("store: 写入库文件 %s 失败: %w", s.path, err)
	}
	return nil
}

// normalize 清空运行时字段(SourceFile / SourceKind / Body / Issues 不入库),
// 并按 id 排序,让落盘结果稳定。
func (s *Store) normalize(lib *Library) {
	servers := make([]model.MCPServer, 0, len(lib.MCPServers))
	for _, m := range lib.MCPServers {
		m.SourceFile = ""
		m.SourceKind = ""
		servers = append(servers, m)
	}
	sort.SliceStable(servers, func(i, j int) bool {
		return strings.ToLower(servers[i].ID) < strings.ToLower(servers[j].ID)
	})
	lib.MCPServers = servers

	sort.SliceStable(lib.Skills, func(i, j int) bool {
		return strings.ToLower(lib.Skills[i].ID) < strings.ToLower(lib.Skills[j].ID)
	})

	sort.SliceStable(lib.Groups, func(i, j int) bool {
		return strings.ToLower(lib.Groups[i].ID) < strings.ToLower(lib.Groups[j].ID)
	})
	for i := range lib.Groups {
		if lib.Groups[i].Name == "" {
			lib.Groups[i].Name = lib.Groups[i].ID
		}
		if lib.Groups[i].Members == nil {
			lib.Groups[i].Members = []string{}
		}
	}
}

// backupExisting 把已存在的 path 复制成 path+"bak-<timestamp>"。
// 文件不存在时静默跳过(首次写入无需备份)。
func (s *Store) backupExisting(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("store: 备份前读取 %s 失败: %w", path, err)
	}

	backup := fmt.Sprintf("%s.bak-%s", path, time.Now().Format(BakStampLayout))
	if err := config.WriteFileAtomic(backup, raw); err != nil {
		return fmt.Errorf("store: 备份 %s → %s 失败: %w", path, backup, err)
	}
	return nil
}

// ImportResult 汇报一次导入的结果:新增几条、更新几条、遇到哪些 issue。
type ImportResult struct {
	Added   int           `json:"added"`
	Updated int           `json:"updated"`
	Issues  []model.Issue `json:"issues,omitempty"`
}

// ImportMCPServersFromFile 解析一个 mcp.json 并合并进库。
// 按 id 去重:库里没有则新增;已有则覆盖(计入 Updated)。
func (s *Store) ImportMCPServersFromFile(path string) (ImportResult, error) {
	var res ImportResult

	servers, issues, err := scan.ParseMCPFile(path)
	res.Issues = append(res.Issues, issues...)
	if err != nil {
		return res, err
	}
	if len(servers) == 0 {
		return res, nil
	}

	lib, err := s.Load()
	if err != nil {
		return res, err
	}

	idx := make(map[string]int, len(lib.MCPServers))
	for i, m := range lib.MCPServers {
		idx[strings.ToLower(m.ID)] = i
	}

	for _, m := range servers {
		key := strings.ToLower(m.ID)
		if i, ok := idx[key]; ok {
			m.SourceKind = model.SourceKindLibrary
			m.SourceFile = ""
			lib.MCPServers[i] = m
			res.Updated++
			continue
		}
		m.SourceKind = model.SourceKindLibrary
		m.SourceFile = ""
		lib.MCPServers = append(lib.MCPServers, m)
		idx[key] = len(lib.MCPServers) - 1
		res.Added++
	}

	if err := s.save(lib); err != nil {
		return res, err
	}
	return res, nil
}

// ImportSkillsFromDir 递归扫描目录里的 SKILL.md,把正文复制进 <data>/skills/<id>/SKILL.md,
// 并合并元信息到库。按 id 去重:已存在则更新(计入 Updated)。
func (s *Store) ImportSkillsFromDir(dir string) (ImportResult, error) {
	var res ImportResult

	lib, err := s.Load()
	if err != nil {
		return res, err
	}
	cfg := config.Defaults()
	skills, err := scan.ScanSkillRoot(dir, cfg.MaxScanDepth)
	if err != nil {
		return res, err
	}
	if len(skills) == 0 {
		return res, nil
	}

	idx := make(map[string]int, len(lib.Skills))
	for i, sk := range lib.Skills {
		idx[strings.ToLower(sk.ID)] = i
	}

	for _, sk := range skills {
		res.Issues = append(res.Issues, sk.Issues...)

		id := sk.ID
		if id == "" {
			id = skillmd.NormalizeID(sk.Name)
		}
		if id == "" {
			res.Issues = append(res.Issues, model.Issue{
				Level:   model.LevelError,
				Code:    skillmd.CodeNameMissing,
				Message: fmt.Sprintf("%s 既没有可用目录名也没有 name,已跳过", sk.Path),
				Hint:    "给该 skill 补 name,或把目录改成 kebab-case 名字",
			})
			continue
		}

		// 复制正文进库。
		raw, err := os.ReadFile(sk.Path)
		if err != nil {
			res.Issues = append(res.Issues, model.Issue{
				Level:   model.LevelError,
				Code:    scan.CodeSkillFileReadError,
				Message: fmt.Sprintf("读取 %s 失败:%v", sk.Path, err),
				Hint:    "检查文件权限或是否被占用",
			})
			continue
		}

		relPath := filepath.ToSlash(filepath.Join(SkillsDirName, id, "SKILL.md"))
		dest := filepath.Join(s.dir, SkillsDirName, id, "SKILL.md")
		if err := s.backupExisting(dest); err != nil {
			return res, err
		}
		if err := config.WriteFileAtomic(dest, raw); err != nil {
			return res, fmt.Errorf("store: 写入库内 skill %s 失败: %w", dest, err)
		}

		entry := LibrarySkill{
			ID:          id,
			Name:        sk.Name,
			Description: sk.Description,
			RelPath:     relPath,
		}
		key := strings.ToLower(id)
		if i, ok := idx[key]; ok {
			lib.Skills[i] = entry
			res.Updated++
			continue
		}
		lib.Skills = append(lib.Skills, entry)
		idx[key] = len(lib.Skills) - 1
		res.Added++
	}

	if err := s.save(lib); err != nil {
		return res, err
	}
	return res, nil
}

// ListMCPServers 返回库里的 MCP,可按 id 前缀过滤(idPrefix 为空表示不过滤)。
func (s *Store) ListMCPServers(idPrefix string) ([]model.MCPServer, error) {
	lib, err := s.Load()
	if err != nil {
		return nil, err
	}
	prefix := strings.ToLower(strings.TrimSpace(idPrefix))

	out := make([]model.MCPServer, 0, len(lib.MCPServers))
	for _, m := range lib.MCPServers {
		if prefix != "" && !strings.HasPrefix(strings.ToLower(m.ID), prefix) {
			continue
		}
		m.SourceKind = model.SourceKindLibrary
		out = append(out, m)
	}
	return out, nil
}

// ListSkills 返回库里的 skill 元信息,可按 id 前缀过滤。
// 不带正文(正文走 ReadSkillBody),避免列表接口把库撑爆。
func (s *Store) ListSkills(idPrefix string) ([]model.Skill, error) {
	lib, err := s.Load()
	if err != nil {
		return nil, err
	}
	prefix := strings.ToLower(strings.TrimSpace(idPrefix))

	out := make([]model.Skill, 0, len(lib.Skills))
	for _, sk := range lib.Skills {
		if prefix != "" && !strings.HasPrefix(strings.ToLower(sk.ID), prefix) {
			continue
		}
		abs := filepath.Join(s.dir, filepath.FromSlash(sk.RelPath))
		item := model.Skill{
			ID:          sk.ID,
			Name:        sk.Name,
			Description: sk.Description,
			Path:        filepath.Clean(abs),
			Root:        s.dir,
			Issues:      nil,
		}
		if st, err := os.Stat(abs); err == nil {
			item.Size = st.Size()
			item.ModifiedUnix = st.ModTime().Unix()
		}
		out = append(out, item)
	}
	return out, nil
}

// ReadSkillBody 读库内某个 skill 的正文。
func (s *Store) ReadSkillBody(id string) (string, error) {
	lib, err := s.Load()
	if err != nil {
		return "", err
	}
	for _, sk := range lib.Skills {
		if strings.EqualFold(sk.ID, id) {
			path := filepath.Join(s.dir, filepath.FromSlash(sk.RelPath))
			raw, err := os.ReadFile(path)
			if err != nil {
				return "", fmt.Errorf("store: 读取 %s 的正文失败(%s): %w", id, path, err)
			}
			_, _, body, _, _ := skillmd.ParseSkill(raw)
			return body, nil
		}
	}
	return "", fmt.Errorf("store: 库里没有 id 为 %q 的 skill", id)
}

// ExportMCPFile 把库里的 MCP 导出成 {"version":1,"servers":[...]} 写到 path。
// 导出前备份已存在的目标文件;运行时不导出运行时字段。
func (s *Store) ExportMCPFile(path string) (int, error) {
	lib, err := s.Load()
	if err != nil {
		return 0, err
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, fmt.Errorf("store: 导出路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	out := struct {
		Version int               `json:"version"`
		Servers []model.MCPServer `json:"servers"`
	}{Version: Version, Servers: []model.MCPServer{}}

	for _, m := range lib.MCPServers {
		m.SourceFile = "" // 运行时字段不导出
		m.SourceKind = ""
		out.Servers = append(out.Servers, m)
	}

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
	return len(out.Servers), nil
}

// ExportSkill 把库里某个 skill 写到 <destRoot>/<id>/SKILL.md。
// 目标已存在时先备份。
func (s *Store) ExportSkill(id, destRoot string) (string, error) {
	lib, err := s.Load()
	if err != nil {
		return "", err
	}

	var found *LibrarySkill
	for i := range lib.Skills {
		if strings.EqualFold(lib.Skills[i].ID, id) {
			found = &lib.Skills[i]
			break
		}
	}
	if found == nil {
		return "", fmt.Errorf("store: 库里没有 id 为 %q 的 skill", id)
	}

	src := filepath.Join(s.dir, filepath.FromSlash(found.RelPath))
	raw, err := os.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("store: 读取库内 skill %s 失败(%s): %w", id, src, err)
	}

	absRoot, err := filepath.Abs(destRoot)
	if err != nil {
		return "", fmt.Errorf("store: 导出目标目录 %q 无法绝对化: %w", destRoot, err)
	}
	absRoot = filepath.Clean(absRoot)

	dest := filepath.Join(absRoot, found.ID, "SKILL.md")
	if err := s.backupExisting(dest); err != nil {
		return "", err
	}
	if err := config.WriteFileAtomic(dest, raw); err != nil {
		return "", fmt.Errorf("store: 写入 %s 失败: %w", dest, err)
	}
	return dest, nil
}

// Stats 是给 bb_status / 状态条用的库统计。
type Stats struct {
	MCPServers int `json:"mcpServers"`
	Skills     int `json:"skills"`
	Backups    int `json:"backups"`
}

// Backup 是一条备份文件的元信息。
type Backup struct {
	// Path 是备份文件的绝对路径。
	Path string `json:"path"`
	// Size 是字节数。
	Size int64 `json:"size"`
	// ModifiedUnix 是最后修改时间(Unix 秒)。
	ModifiedUnix int64 `json:"modifiedUnix"`
}

// isBackupName 判断文件名是否是本包写的备份(*.bak-<时间戳>)。
func isBackupName(name string) bool {
	return strings.Contains(name, ".bak-")
}

// Backups 列出数据目录下的备份文件,新的在前。
//
// 备份有两处:库文件在 <data>/library.json.bak-*,导入的 skill 在
// <data>/skills/<id>/SKILL.md.bak-*,所以除了顶层目录还要下探一层 —— 只数顶层
// 会让"备份数"少算,用户看到备份却数不到。
func (s *Store) Backups() ([]Backup, error) {
	var out []Backup

	collect := func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !isBackupName(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, Backup{
				Path:         filepath.Join(dir, e.Name()),
				Size:         info.Size(),
				ModifiedUnix: info.ModTime().Unix(),
			})
		}
	}

	collect(s.dir)
	skillsDir := filepath.Join(s.dir, SkillsDirName)
	if entries, err := os.ReadDir(skillsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				collect(filepath.Join(skillsDir, e.Name()))
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].ModifiedUnix != out[j].ModifiedUnix {
			return out[i].ModifiedUnix > out[j].ModifiedUnix
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// Stats 统计库条目数与备份文件数。
func (s *Store) Stats() (Stats, error) {
	lib, err := s.Load()
	if err != nil {
		return Stats{}, err
	}

	var st Stats
	st.MCPServers = len(lib.MCPServers)
	st.Skills = len(lib.Skills)

	if backups, err := s.Backups(); err == nil {
		st.Backups = len(backups)
	}
	return st, nil
}

// IDSet 把 MCP 列表压成 id 集合(小写),供往返一致性断言用。
func IDSet(servers []model.MCPServer) map[string]struct{} {
	out := make(map[string]struct{}, len(servers))
	for _, m := range servers {
		out[strings.ToLower(m.ID)] = struct{}{}
	}
	return out
}

// SkillMetaSet 把 skill 压成 "id|name|description" 集合,供往返一致性断言用。
func SkillMetaSet(skills []model.Skill) map[string]struct{} {
	out := make(map[string]struct{}, len(skills))
	for _, sk := range skills {
		out[strings.ToLower(sk.ID)+"|"+sk.Name+"|"+sk.Description] = struct{}{}
	}
	return out
}
