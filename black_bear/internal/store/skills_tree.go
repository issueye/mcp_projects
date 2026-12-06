package store

// 本文件负责"整个技能目录"的导入/导出。
//
// 一个 skill 不只有 SKILL.md：还可能带 references/、scripts/、assets/、templates/。
// 早期实现只复制 SKILL.md，库内副本会丢附件；这里改成按相对路径复制整棵目录树。

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// copySkillTree 把 srcRoot 下的普通文件按相对路径复制到 destRoot。
//
// 规则：
//   - 目录按需创建；每个已存在的目标文件先备份（dest.bak-<时间戳>）。
//   - 跳过符号链接、.git 与 node_modules，避免环与无关仓库。
//   - 跳过本库自己的备份文件（名字含 .bak-）与常见的系统垃圾文件。
//   - 源目录与目标目录重叠时直接报错：从库内目录导入到自身会边读边写。
//
// 返回复制的文件数。目录本身不计入。
func (s *Store) copySkillTree(srcRoot, destRoot string) (int, error) {
	srcAbs, err := filepath.Abs(srcRoot)
	if err != nil {
		return 0, fmt.Errorf("源目录 %q 无法绝对化: %w", srcRoot, err)
	}
	destAbs, err := filepath.Abs(destRoot)
	if err != nil {
		return 0, fmt.Errorf("目标目录 %q 无法绝对化: %w", destRoot, err)
	}
	srcAbs, destAbs = filepath.Clean(srcAbs), filepath.Clean(destAbs)

	info, err := os.Stat(srcAbs)
	if err != nil {
		return 0, fmt.Errorf("读取源目录 %s 失败(检查路径与权限): %w", srcAbs, err)
	}
	if !info.IsDir() {
		return 0, fmt.Errorf("源路径 %s 不是目录", srcAbs)
	}
	if skillTreeOverlap(srcAbs, destAbs) {
		return 0, fmt.Errorf("源目录 %s 与目标目录 %s 重叠,不能导入到自身", srcAbs, destAbs)
	}
	if err := os.MkdirAll(destAbs, 0o755); err != nil {
		return 0, fmt.Errorf("创建目标目录 %s 失败: %w", destAbs, err)
	}

	copied := 0
	err = filepath.WalkDir(srcAbs, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcAbs, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		name := d.Name()
		if d.Type()&os.ModeSymlink != 0 {
			return nil // 不跟随符号链接
		}
		if d.IsDir() {
			if name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			if err := os.MkdirAll(filepath.Join(destAbs, rel), 0o755); err != nil {
				return fmt.Errorf("创建目录 %s 失败: %w", rel, err)
			}
			return nil
		}
		if strings.Contains(name, ".bak-") || name == ".DS_Store" || name == "Thumbs.db" {
			return nil
		}

		dest := filepath.Join(destAbs, rel)
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return fmt.Errorf("创建目录 %s 失败: %w", filepath.Dir(rel), err)
		}
		if err := s.copyFileAtomic(path, dest); err != nil {
			return fmt.Errorf("复制 %s 失败: %w", rel, err)
		}
		copied++
		return nil
	})
	if err != nil {
		return copied, err
	}
	return copied, nil
}

// copyFileAtomic 备份已有目标文件后，用同目录临时文件 + rename 写新内容。
// 用流式复制而不是 os.ReadFile：assets 里可能有图片/压缩包，不该整块进内存。
func (s *Store) copyFileAtomic(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil // 非普通文件不复制（符号链接在上面已跳过）
	}
	if err := s.backupExisting(dest); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".copy-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := io.Copy(tmp, in); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// skillTreeOverlap 报告两个目录是否有包含关系（含相等），用于拒绝自导入/自导出。
func skillTreeOverlap(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	within := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		if err != nil {
			return false
		}
		return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return within(a, b) || within(b, a)
}
