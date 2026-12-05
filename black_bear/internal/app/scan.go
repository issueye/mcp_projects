package app

// 本文件把"按配置全量扫描"的结果落到界面上。扫描逻辑本身在 scan.Run:
// 管理台与 MCP server 进程共用同一份,这里只负责把出过的问题说给人听。

import (
	"fmt"
	"strings"

	"blackbear/internal/scan"
)

// summarizeScanProblems 把扫描问题压成一句给状态条 / Toast 的话;没有问题返回空串。
//
// SPEC 6.10 要求"不许静默失败":坏掉的 mcp.json、被跳过的条目都得让人看见,
// 而不是列表悄悄少几项。路径不存在的不算在内——缺省候选里本来就有不存在的,
// 设置页单独列它们;只有在"什么都没扫到"时才拿它来解释原因。
func summarizeScanProblems(res scan.Result) string {
	if len(res.Servers) == 0 && len(res.Skills) == 0 {
		if missing := missingScanProblems(res.Problems); len(missing) > 0 {
			return fmt.Sprintf("没有扫描到任何条目;%d 个配置路径不存在(首个: %s)", len(missing), missing[0].Path)
		}
	}

	problems := activeScanProblems(res.Problems)
	if len(problems) == 0 {
		return ""
	}
	parts := make([]string, 0, len(problems))
	for _, p := range problems {
		parts = append(parts, clipPath(p.Path, 56)+": "+problemReason(p))
	}
	shown, more := parts, ""
	if len(parts) > 2 {
		shown, more = parts[:2], fmt.Sprintf(";另有 %d 处,详见设置页", len(parts)-2)
	}
	return fmt.Sprintf("扫描时有 %d 处配置没能用上: %s%s", len(parts), strings.Join(shown, "; "), more)
}

// problemReason 用一句话概括一个扫描问题的原因。
func problemReason(p scan.Problem) string {
	if p.Message != "" {
		return firstLine(p.Message)
	}
	lines := make([]string, 0, len(p.Issues))
	for _, it := range p.Issues {
		lines = append(lines, it.Message)
	}
	return strings.Join(lines, "; ")
}

// problemDetail 是设置页用的多行说明:路径级原因,或每条被跳过条目的码、原因与提示。
func problemDetail(p scan.Problem) string {
	if p.Message != "" {
		return p.Message
	}
	lines := make([]string, 0, len(p.Issues))
	for _, it := range p.Issues {
		line := fmt.Sprintf("[%s] %s %s", it.Level, it.Code, it.Message)
		if it.Hint != "" {
			line += "\n提示: " + it.Hint
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// activeScanProblems 返回"配置里有、实际没能用上"的问题(不含路径不存在的)。
func activeScanProblems(problems []scan.Problem) []scan.Problem {
	var out []scan.Problem
	for _, p := range problems {
		if !p.Missing {
			out = append(out, p)
		}
	}
	return out
}

func missingScanProblems(problems []scan.Problem) []scan.Problem {
	var out []scan.Problem
	for _, p := range problems {
		if p.Missing {
			out = append(out, p)
		}
	}
	return out
}

func firstLine(s string) string {
	return strings.SplitN(s, "\n", 2)[0]
}
