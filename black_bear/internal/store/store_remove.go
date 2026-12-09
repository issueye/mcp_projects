package store

// 本文件是"移除/编辑"这一类写操作的落点：删库条目、删源文件里的条目、
// 把要覆盖或删除的 SKILL 文件先搬进 <data>/trash 再动原文件。
//
// 安全约定（SPEC 第 8 节负向标准）：
//   - 任何不在数据目录下的路径，只有用户从列表里明确点名的那一个才会被写/删；
//   - 删除前一律先复制到 <data>/trash/<时间戳>-<随机>/，失败则不删；
//   - 备份目录始终在数据目录内，不去用户目录里撒 *.bak-* 文件。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blackbear/internal/config"
	"blackbear/internal/model"
	"blackbear/internal/scan"
)

// TrashDirName 是软删除目录名，位于数据目录下。
const TrashDirName = "trash"

// trashRoot 返回（并创建）软删除根目录。
func (s *Store) trashRoot() (string, error) {
	root := filepath.Join(s.dir, TrashDirName)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("store: 创建回收目录 %s 失败（检查权限）: %w", root, err)
	}
	return root, nil
}

// TrashPath 把 path（文件或目录）复制到 <data>/trash/<时间戳>-<随机>/ 下，
// 返回副本路径；原文件不动。调用方负责在确认之后删除原文件。
func (s *Store) TrashPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("store: 路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("store: 备份 %s 失败（文件不可读）: %w", abs, err)
	}

	root, err := s.trashRoot()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, time.Now().Format("20060102-150405")+"-")
	if err != nil {
		return "", fmt.Errorf("store: 创建回收子目录失败: %w", err)
	}

	dest := filepath.Join(dir, filepath.Base(abs))
	if info.IsDir() {
		err = copyDir(abs, dest)
	} else {
		err = copyFile(abs, dest, info.Mode())
	}
	if err != nil {
		// 半份副本没有保留价值，清掉，免得用户以为备份成功。
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dest, nil
}

// copyFile 复制一个文件并保留权限位。
func copyFile(src, dest string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("store: 读取 %s 失败: %w", src, err)
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("store: 创建回收目录失败: %w", err)
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode.Perm())
	if err != nil {
		return fmt.Errorf("store: 写回收副本 %s 失败: %w", dest, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("store: 复制 %s → %s 失败: %w", src, dest, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("store: 关闭回收副本 %s 失败: %w", dest, err)
	}
	return nil
}

// copyDir 递归复制目录；符号链接按链接本身复制（不跟随）。
func copyDir(src, dest string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		switch {
		case info.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		default:
			return copyFile(path, target, info.Mode())
		}
	})
}

// DeleteMCPServerFromLibrary 从 library.json 删除一条 MCP，并把该 id 从所有配置组
// 的成员里摘掉（否则组端点会一直报"成员不在库里"）。写库前自动备份。
func (s *Store) DeleteMCPServerFromLibrary(id string) error {
	lib, err := s.Load()
	if err != nil {
		return err
	}

	idx := -1
	for i, m := range lib.MCPServers {
		if strings.EqualFold(m.ID, id) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("store: 库里没有 id 为 %q 的 MCP", id)
	}
	lib.MCPServers = append(lib.MCPServers[:idx], lib.MCPServers[idx+1:]...)

	for i := range lib.Groups {
		lib.Groups[i].Members = removeFold(lib.Groups[i].Members, id)
	}
	return s.save(lib)
}

// RemoveMCPServerFromFile 从指定的 mcp.json 删除同 id 的条目，并保持
// {"version":1,"servers":[...]} 的标准形态；写前备份目标文件。
func (s *Store) RemoveMCPServerFromFile(id, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("store: 目标路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	servers, issues, err := scan.ParseMCPFile(abs)
	if err != nil {
		return err
	}
	// ParseMCPFile 会跳过坏条目；若直接回写会把这些条目一起删掉。
	// 宁可拒绝移除，也不做连带删除。
	if len(issues) > 0 {
		return fmt.Errorf("store: %s 里有 %d 条无法解析的条目（首个：%s），先修好再移除",
			abs, len(issues), issues[0].Message)
	}

	out := make([]model.MCPServer, 0, len(servers))
	found := false
	for _, m := range servers {
		if strings.EqualFold(m.ID, id) {
			found = true
			continue
		}
		m.SourceFile = ""
		m.SourceKind = ""
		out = append(out, m)
	}
	if !found {
		return fmt.Errorf("store: %s 里没有 id 为 %q 的条目", abs, id)
	}

	payload := struct {
		Version int               `json:"version"`
		Servers []model.MCPServer `json:"servers"`
	}{Version: Version, Servers: out}
	raw, err := marshalIndent(payload)
	if err != nil {
		return err
	}

	if err := s.backupExisting(abs); err != nil {
		return err
	}
	if err := config.WriteFileAtomic(abs, raw); err != nil {
		return fmt.Errorf("store: 写入 %s 失败: %w", abs, err)
	}
	return nil
}

// DeleteSkillFromLibrary 从 library.json 删除一条 skill，并把库内实体目录搬进回收站。
// 先搬目录再写库：写库失败时副本还在回收站，不会出现"条目没了、文件也没了"。
func (s *Store) DeleteSkillFromLibrary(id string) error {
	lib, err := s.Load()
	if err != nil {
		return err
	}

	idx := -1
	for i, sk := range lib.Skills {
		if strings.EqualFold(sk.ID, id) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("store: 库里没有 id 为 %q 的 skill", id)
	}

	dir, err := s.skillDirOf(lib.Skills[idx])
	if err != nil {
		return err
	}
	// 目录可能已被手工删掉：这时只清库条目，不必失败。
	trash := ""
	if _, statErr := os.Stat(dir); statErr == nil {
		trash, err = s.TrashPath(dir)
		if err != nil {
			return err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("store: 检查库内 skill 目录 %s 失败: %w", dir, statErr)
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("store: 删除库内 skill 目录 %s 失败: %w", dir, err)
	}

	lib.Skills = append(lib.Skills[:idx], lib.Skills[idx+1:]...)
	if err := s.save(lib); err != nil {
		// 写库失败就把实体搬回来，避免"条目还在、文件没了"。
		if trash != "" {
			_ = copyDir(trash, dir)
		}
		return err
	}
	return nil
}

// skillDirOf 把库内 skill 的 RelPath 解析成绝对目录，并挡住越界路径。
func (s *Store) skillDirOf(sk LibrarySkill) (string, error) {
	abs := filepath.Join(s.dir, filepath.FromSlash(sk.RelPath))
	abs = filepath.Clean(abs)
	root := s.dir + string(os.PathSeparator)
	if abs != s.dir && !strings.HasPrefix(strings.ToLower(abs), strings.ToLower(root)) {
		return "", fmt.Errorf("store: skill %q 的路径 %s 越出了数据目录", sk.ID, abs)
	}
	return filepath.Dir(abs), nil
}

// DeleteSkillFile 把磁盘上的 SKILL 文件先复制进回收站，再删除原文件。
// 返回回收站里的副本路径，供 UI 提示用户可恢复。
func (s *Store) DeleteSkillFile(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("store: 路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	dest, err := s.TrashPath(abs)
	if err != nil {
		return "", err
	}
	if err := os.Remove(abs); err != nil {
		return "", fmt.Errorf("store: 删除 %s 失败（副本在 %s）: %w", abs, dest, err)
	}
	return dest, nil
}

// WriteSkillFile 覆盖一个 SKILL.md：旧内容（若存在）先进回收站，再原子写新内容。
// 返回旧内容的回收站副本路径（新文件没有旧内容时为空）。
func (s *Store) WriteSkillFile(path string, data []byte) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("store: 路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	trash := ""
	if _, statErr := os.Stat(abs); statErr == nil {
		trash, err = s.TrashPath(abs)
		if err != nil {
			return "", err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", fmt.Errorf("store: 检查 %s 失败: %w", abs, statErr)
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", fmt.Errorf("store: 创建 %s 的目录失败: %w", filepath.Dir(abs), err)
	}
	if err := config.WriteFileAtomic(abs, data); err != nil {
		// 写失败就把旧内容放回去（副本仍在 trash 里留底）。
		if trash != "" {
			_ = copyFile(trash, abs, 0o644)
		}
		return "", fmt.Errorf("store: 写入 %s 失败: %w", abs, err)
	}
	return trash, nil
}

// UpdateSkillMeta 把库内 skill 的 name/description 更新为文件里的最新值。
func (s *Store) UpdateSkillMeta(id, name, description string) error {
	lib, err := s.Load()
	if err != nil {
		return err
	}
	for i := range lib.Skills {
		if strings.EqualFold(lib.Skills[i].ID, id) {
			lib.Skills[i].Name = name
			lib.Skills[i].Description = description
			return s.save(lib)
		}
	}
	return fmt.Errorf("store: 库里没有 id 为 %q 的 skill", id)
}

// DeleteBackup 删除数据目录内的一条备份文件。只接受 *.bak-* 且必须位于数据目录内。
func (s *Store) DeleteBackup(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("store: 路径 %q 无法绝对化: %w", path, err)
	}
	abs = filepath.Clean(abs)

	root := s.dir + string(os.PathSeparator)
	if !strings.HasPrefix(strings.ToLower(abs), strings.ToLower(root)) {
		return fmt.Errorf("store: %s 不在数据目录内，拒绝删除", abs)
	}
	if !isBackupName(filepath.Base(abs)) {
		return fmt.Errorf("store: %s 不是备份文件，拒绝删除", abs)
	}
	if err := os.Remove(abs); err != nil {
		return fmt.Errorf("store: 删除备份 %s 失败: %w", abs, err)
	}
	return nil
}

// marshalIndent 统一缩进 + 末尾换行，保证写出的文件与导出格式一致。
func marshalIndent(v any) ([]byte, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("store: 序列化失败: %w", err)
	}
	return append(raw, '\n'), nil
}

// removeFold 从字符串切片里去掉与 v 大小写不敏感相等的项。
func removeFold(set []string, v string) []string {
	out := set[:0]
	for _, s := range set {
		if !strings.EqualFold(s, v) {
			out = append(out, s)
		}
	}
	return out
}
