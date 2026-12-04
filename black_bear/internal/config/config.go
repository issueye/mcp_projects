// Package config 负责数据目录解析与 config.json 的读写。
//
// 数据目录优先级:显式 -data 参数 > 环境变量 BLACK_BEAR_DATA > <UserHome>/.adago/black_bear。
// 读写一律原子(临时文件 + rename),避免半截文件让下一次启动读不动。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// AppDirName 是默认数据目录名,挂在 <UserHome>/.adago 下。
	AppDirName = "black_bear"
	// EnvDataDir 是覆盖数据目录的环境变量名。
	EnvDataDir = "BLACK_BEAR_DATA"
	// FileName 是配置文件名。
	FileName = "config.json"
	// Version 是配置文件版本号。
	Version = 1

	// MaxWalkUpLevels 是"从当前工作目录向上找 .adago/mcp.json"的层数上限。
	MaxWalkUpLevels = 5

	// 各超时/深度的缺省值,与 SPEC 5.1 一致。
	DefaultProbeTimeoutSec = 20
	DefaultCallTimeoutSec  = 60
	DefaultMaxScanDepth    = 6
	// DefaultGatewayPort 是配置组网关的缺省端口（只监听 127.0.0.1）。
	DefaultGatewayPort = 8790
)

// Config 是 config.json 的内存形态。字段顺序与 json tag 以 SPEC 5.1 为准。
type Config struct {
	// MCPFiles 是要扫描的 mcp.json 绝对路径列表。
	MCPFiles []string `json:"mcpFiles"`
	// SkillRoots 是已知的 skill 根目录(绝对路径)。
	SkillRoots []string `json:"skillRoots"`
	// SearchRoots 是按需递归搜索 SKILL.md 的目录。
	SearchRoots []string `json:"searchRoots"`
	// ProbeTimeoutSec 是探测 MCP server 的超时(秒)。
	ProbeTimeoutSec int `json:"probeTimeoutSec"`
	// CallTimeoutSec 是调用单个 MCP 工具的超时(秒)。
	CallTimeoutSec int `json:"callTimeoutSec"`
	// MaxScanDepth 是 skill 目录递归扫描的深度上限。
	MaxScanDepth int `json:"maxScanDepth"`
	// GatewayPort 是配置组网关的监听端口（127.0.0.1，默认 8790）。
	GatewayPort int `json:"gatewayPort"`
}

// Path 返回某个数据目录下 config.json 的绝对路径。
func Path(dir string) string {
	return filepath.Join(dir, FileName)
}

// ResolveDataDir 按优先级算出数据目录并绝对化:
// 显式 flagValue > 环境变量 BLACK_BEAR_DATA > <UserHome>/.adago/black_bear。
// 返回的路径已经 Clean,但不保证存在(由调用方决定是否 MkdirAll)。
func ResolveDataDir(flagValue string) (string, error) {
	dir := strings.TrimSpace(flagValue)
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv(EnvDataDir))
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("config: 无法定位用户主目录,请用 -data 或 %s 显式指定: %w", EnvDataDir, err)
		}
		dir = filepath.Join(home, ".adago", AppDirName)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("config: 数据目录 %q 无法绝对化: %w", dir, err)
	}
	return filepath.Clean(abs), nil
}

// Defaults 返回带缺省值的配置。mcpFiles 的缺省候选来自 DefaultMCPFiles,
// 其中主目录两条路径无论存在与否都保留,便于 UI 显示"未找到"。
func Defaults() Config {
	cfg := Config{
		MCPFiles:        DefaultMCPFiles(),
		SkillRoots:      nil,
		SearchRoots:     nil,
		ProbeTimeoutSec: DefaultProbeTimeoutSec,
		CallTimeoutSec:  DefaultCallTimeoutSec,
		MaxScanDepth:    DefaultMaxScanDepth,
		GatewayPort:     DefaultGatewayPort,
	}
	return cfg
}

// DefaultMCPFiles 算出缺省要扫描的 mcp.json 集合:
//   - <home>/.adago/mcp.json 与 <home>/.adago/.adago/mcp.json(总是包含,供 UI 标记未找到);
//   - 从当前工作目录向上最多 MaxWalkUpLevels 层找到的 .adago/mcp.json(存在才算)。
//
// 结果一律绝对化、Clean,并按大小写不敏感去重。
func DefaultMCPFiles() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".adago", "mcp.json"))
		out = append(out, filepath.Join(home, ".adago", ".adago", "mcp.json"))
	}
	if cwd, err := os.Getwd(); err == nil {
		out = append(out, walkUpMCPFiles(cwd, MaxWalkUpLevels)...)
	}
	return DedupAbs(out)
}

// walkUpMCPFiles 从 cwd 起向上找 .adago/mcp.json,最多走 maxUp 个父目录
// (cwd 自身也算一个候选,因此最多探测 maxUp+1 个位置)。只保留存在的文件。
func walkUpMCPFiles(cwd string, maxUp int) []string {
	cwd, err := filepath.Abs(cwd)
	if err != nil {
		return nil
	}
	cwd = filepath.Clean(cwd)

	var found []string
	dir := cwd
	for hop := 0; hop <= maxUp; hop++ {
		cand := filepath.Join(dir, ".adago", "mcp.json")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			found = append(found, cand)
		}
		parent := filepath.Dir(dir)
		if parent == dir { // 到盘符根,不能再上
			break
		}
		dir = parent
	}
	return found
}

// DedupAbs 把路径列表绝对化 + Clean,并按大小写不敏感去重,保持首次出现顺序。
// 空字符串与无法绝对化的项被丢弃。
func DedupAbs(paths []string) []string {
	out := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		key := strings.ToLower(abs)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, abs)
	}
	return out
}

// Load 读取 <dir>/config.json 并归一化。文件不存在时返回 Defaults 且不报错
// (首次启动不该失败)。坏 JSON / 无权限的返回值里带具体路径,方便自纠。
func Load(dir string) (*Config, error) {
	path := Path(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := Defaults()
			return &cfg, nil
		}
		return nil, fmt.Errorf("config: 读取配置 %s 失败(检查文件权限或是否被其他进程独占): %w", path, err)
	}

	var cfg Config
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("config: 解析配置 %s 失败(该文件需是合法 JSON,可删除后重新生成): %w", path, err)
	}

	cfg.Normalize()
	return &cfg, nil
}

// Normalize 补齐零值字段:超时/深度 <=0 时回落缺省值,mcpFiles 为空时用缺省候选。
// 路径列表统一绝对化去重。
func (c *Config) Normalize() {
	if c.ProbeTimeoutSec <= 0 {
		c.ProbeTimeoutSec = DefaultProbeTimeoutSec
	}
	if c.CallTimeoutSec <= 0 {
		c.CallTimeoutSec = DefaultCallTimeoutSec
	}
	if c.MaxScanDepth <= 0 {
		c.MaxScanDepth = DefaultMaxScanDepth
	}
	if c.GatewayPort <= 0 || c.GatewayPort > 65535 {
		c.GatewayPort = DefaultGatewayPort
	}
	if len(c.MCPFiles) == 0 {
		c.MCPFiles = DefaultMCPFiles()
	} else {
		c.MCPFiles = DedupAbs(c.MCPFiles)
	}
	c.SkillRoots = DedupAbs(c.SkillRoots)
	c.SearchRoots = DedupAbs(c.SearchRoots)
}

// Save 原子写入 <dir>/config.json:先写同目录临时文件,再 rename 覆盖。
// 临时文件命名不含时间戳后缀,关闭失败会被清理,不留垃圾。
func Save(dir string, cfg Config) error {
	cfg.Normalize()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("config: 创建数据目录 %s 失败: %w", dir, err)
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("config: 序列化配置失败: %w", err)
	}
	raw = append(raw, '\n')

	path := Path(dir)
	if err := WriteFileAtomic(path, raw); err != nil {
		return fmt.Errorf("config: 写入配置 %s 失败: %w", path, err)
	}
	return nil
}

// WriteFileAtomic 把 data 原子写到 path(同目录临时文件 + rename)。
// 供 config 与 store 共用,避免两处各写一份容易踩坑的临时文件逻辑。
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}

	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败(%s): %w", dir, err)
	}
	tmp := f.Name()

	cleanup := func() {
		f.Close()
		os.Remove(tmp)
	}

	if _, err := f.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("写入临时文件 %s 失败: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("同步临时文件 %s 失败: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("关闭临时文件 %s 失败: %w", tmp, err)
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("设置临时文件 %s 权限失败: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("重命名 %s → %s 失败: %w", tmp, path, err)
	}
	return nil
}

// MissingMCPFiles 返回 mcpFiles 里当前不存在的项。UI 用它把缺省候选标记成"未找到"。
func MissingMCPFiles(cfg Config) []string {
	var missing []string
	for _, p := range cfg.MCPFiles {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			missing = append(missing, p)
		}
	}
	return missing
}
