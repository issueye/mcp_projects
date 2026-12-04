package mcp

import (
	"context"
	"os"

	"github.com/mark3labs/mcp-go/server"
)

// RunStdio 以 stdio MCP server 形态阻塞运行(black-bear mcp 子命令的入口)。
//
// 硬约束:stdout 是 JSON-RPC 通道。本函数内**绝不能**往 os.Stdout 打印任何东西
// (包括日志、调试输出、fmt.Println)。所有日志必须走 os.Stderr —— 一行多余的
// stdout 文本就会破坏协议,让客户端解析失败。需要诊断信息时用 log 包并
// SetOutput(os.Stderr)。
func RunStdio(d Deps) error {
	srv := NewServer(d)
	stdio := server.NewStdioServer(srv)
	// Listen 会一直读到 stdin EOF;客户端关闭管道即正常退出。
	return stdio.Listen(context.Background(), os.Stdin, os.Stdout)
}
