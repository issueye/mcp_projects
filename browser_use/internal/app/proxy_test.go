package app

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"browseruse/internal/config"
)

func TestMergeBrowserArgs(t *testing.T) {
	if got := mergeBrowserArgs("", []string{"--a", " --b "}); got != "--a --b" {
		t.Fatalf("merge = %q", got)
	}
	if got := mergeBrowserArgs("--remote-debugging-port=0", []string{"--proxy-server=http://p:1"}); got != "--remote-debugging-port=0 --proxy-server=http://p:1" {
		t.Fatalf("merge existing = %q", got)
	}
}

func TestHasProxySwitch(t *testing.T) {
	for _, args := range []string{"--proxy-server=http://p:1", "--no-proxy-server", "--proxy-pac-url=http://p/pac"} {
		if !hasProxySwitch(args) {
			t.Fatalf("%q should count as a proxy switch", args)
		}
	}
	if hasProxySwitch("--remote-debugging-port=0") {
		t.Fatal("debug port is not a proxy switch")
	}
}

func TestApplyProxySetsWebView2Arguments(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("WebView2 arguments are Windows-only")
	}
	t.Setenv(webview2ArgsEnv, "")
	p := config.ProxyConfig{
		Mode:   config.ProxyManual,
		Server: "127.0.0.1:7890",
		Bypass: []string{"localhost"},
	}
	if err := applyProxy(p); err != nil {
		t.Fatalf("applyProxy: %v", err)
	}
	got := os.Getenv(webview2ArgsEnv)
	for _, want := range []string{"--proxy-server=http://127.0.0.1:7890", "--proxy-bypass-list=localhost"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s missing %q", got, want)
		}
	}
}

func TestApplyProxyRejectsExistingProxySwitches(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("WebView2 arguments are Windows-only")
	}
	t.Setenv(webview2ArgsEnv, "--proxy-server=http://old:1")
	err := applyProxy(config.ProxyConfig{Mode: config.ProxyDirect})
	if err == nil || !strings.Contains(err.Error(), "already contains proxy switches") {
		t.Fatalf("err = %v", err)
	}
}

func TestApplyProxySystemNoop(t *testing.T) {
	t.Setenv(webview2ArgsEnv, "")
	if err := applyProxy(config.ProxyConfig{Mode: config.ProxySystem}); err != nil {
		t.Fatalf("system: %v", err)
	}
	if got := os.Getenv(webview2ArgsEnv); got != "" {
		t.Fatalf("system mode set %q", got)
	}
}
