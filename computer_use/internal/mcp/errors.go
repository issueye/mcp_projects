//go:build windows

package mcp

// 本文件是转发失败的映射：本地 API 的错误 → 稳定错误码 + 可自纠提示。
// 文本形态与 browser-use 的 errorResult 一致（code: message，再各起一行
// hint），两个模块给模型看到的是同一种错误信封。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// 转发失败的稳定错误码。模型按 code 分支、按 hint 自纠；不要改已发布的码。
const (
	// CodeAppUnreachable：本机 API 连不上（程序没启动 / 端口不对）。
	CodeAppUnreachable = "app.unreachable"
	// CodeAppUnauthorized：API 的 Bearer token 不对。
	CodeAppUnauthorized = "app.unauthorized"
	// CodeAppNotFound：路由不存在（通常是代理比程序新）。
	CodeAppNotFound = "app.not_found"
	// CodeAppConflict：程序当前状态不允许该操作（暂停中、蒙板关闭等）。
	CodeAppConflict = "app.conflict"
	// CodeAppFailed：API 明确拒绝了这次调用，其余情况。
	CodeAppFailed = "app.failed"
	// CodeBadResponse：API 回了非法 JSON。
	CodeBadResponse = "app.bad_response"
	// CodeBadArguments：工具参数不是合法 JSON 对象，或缺少必填项。
	CodeBadArguments = "tool.invalid_arguments"
	// CodeUnknownTool：工具表与 dispatch 不同步（内部 bug，测试会拦住）。
	CodeUnknownTool = "tool.unknown"
)

// callError 是带稳定错误码与提示的失败。用 errors.As 取回，别只比字符串。
type callError struct {
	Code string
	Msg  string
	Hint string
}

func (e *callError) Error() string { return e.Msg }

// callFail 构造一条 callError。
func callFail(code, msg, hint string) error {
	return &callError{Code: code, Msg: msg, Hint: hint}
}

// errorResult 把转发失败变成 isError 结果，保留稳定错误码与可自纠提示。
func errorResult(err error) *mcpgo.CallToolResult {
	var ce *callError
	if errors.As(err, &ce) {
		var b strings.Builder
		b.WriteString(ce.Code)
		if ce.Msg != "" {
			b.WriteString(": ")
			b.WriteString(ce.Msg)
		}
		if ce.Hint != "" {
			b.WriteString("\nhint: ")
			b.WriteString(ce.Hint)
		}
		return mcpgo.NewToolResultError(b.String())
	}
	return mcpgo.NewToolResultError(err.Error())
}

// statusCode 把 HTTP 状态映射成错误码与提示：让模型分清"没启动"、"token 不对"、
// "状态不允许"与"参数问题"，而不是每次都收到同一句 app.failed。
func statusCode(status int) (code, hint string) {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return CodeAppUnauthorized, "set COMPUTER_USE_TOKEN (or --token) to the app's token"
	case http.StatusNotFound:
		return CodeAppNotFound, "the app may be older than this proxy; rebuild both from the same source"
	case http.StatusConflict:
		return CodeAppConflict, "check the app's state (paused, or started with --no-mask) and retry"
	default:
		return CodeAppFailed, ""
	}
}

// httpStatusError 把一次非 2xx 响应变成 callError，正文里的 error 字段优先。
func httpStatusError(status int, raw []byte) error {
	msg := strings.TrimSpace(string(raw))
	var e struct {
		Error string `json:"error"`
	}
	if json.Valid(raw) && json.Unmarshal(raw, &e) == nil && e.Error != "" {
		msg = e.Error
	}
	code, hint := statusCode(status)
	if msg == "" {
		msg = http.StatusText(status)
	}
	return callFail(code, fmt.Sprintf("%s (HTTP %d)", msg, status), hint)
}
