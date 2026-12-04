package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProxyDefaults(t *testing.T) {
	cfg := Default()
	if cfg.Proxy.Mode != ProxySystem {
		t.Fatalf("default proxy mode = %q, want system", cfg.Proxy.Mode)
	}
	if got := strings.Join(cfg.Proxy.Bypass, ","); got != "localhost,127.0.0.1" {
		t.Fatalf("default bypass = %q", got)
	}
}

func TestProxyWebView2Args(t *testing.T) {
	manual := ProxyConfig{
		Mode:   ProxyManual,
		Server: "127.0.0.1:7890",
		Bypass: []string{"localhost", "*.internal"},
	}
	args, err := manual.WebView2Args()
	if err != nil {
		t.Fatalf("manual: %v", err)
	}
	want := []string{"--proxy-server=http://127.0.0.1:7890", "--proxy-bypass-list=localhost;*.internal"}
	if strings.Join(args, "|") != strings.Join(want, "|") {
		t.Fatalf("manual args = %v, want %v", args, want)
	}

	direct := ProxyConfig{Mode: ProxyDirect}
	args, err = direct.WebView2Args()
	if err != nil || len(args) != 1 || args[0] != "--no-proxy-server" {
		t.Fatalf("direct args = %v err = %v", args, err)
	}

	system := ProxyConfig{Mode: ProxySystem}
	args, err = system.WebView2Args()
	if err != nil || len(args) != 0 {
		t.Fatalf("system args = %v err = %v", args, err)
	}
}

func TestProxyServerURL(t *testing.T) {
	cases := []struct {
		server string
		host   string
		err    bool
	}{
		{"127.0.0.1:7890", "127.0.0.1:7890", false},
		{"http://proxy.lan:8080", "proxy.lan:8080", false},
		{"socks5://127.0.0.1:1080", "127.0.0.1:1080", false},
		{"https://proxy.lan:8443", "proxy.lan:8443", false},
		{"ftp://proxy.lan:21", "", true},
		{"http://user:pass@proxy.lan:8080", "", true},
		{"http://proxy.lan:8080/path", "", true},
		{"", "", true},
	}
	for _, c := range cases {
		p := ProxyConfig{Mode: ProxyManual, Server: c.server}
		u, err := p.ServerURL()
		if c.err {
			if err == nil {
				t.Fatalf("%q: expected an error, got %v", c.server, u)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", c.server, err)
		}
		if u.Host != c.host {
			t.Fatalf("%q host = %q, want %q", c.server, u.Host, c.host)
		}
	}
}

func TestProxyHostPort(t *testing.T) {
	cases := []struct {
		server string
		host   string
		port   int
	}{
		{"http://proxy.lan:8080", "proxy.lan", 8080},
		{"proxy.lan", "proxy.lan", 80},
		{"https://proxy.lan", "proxy.lan", 443},
		{"socks5://proxy.lan", "proxy.lan", 1080},
		{"[::1]:7890", "::1", 7890},
	}
	for _, c := range cases {
		p := ProxyConfig{Mode: ProxyManual, Server: c.server}
		host, port, err := p.HostPort()
		if err != nil || host != c.host || port != c.port {
			t.Fatalf("%q = %q:%d err=%v, want %q:%d", c.server, host, port, err, c.host, c.port)
		}
	}
}

func TestProxyNormalizeAndEnvCredentials(t *testing.T) {
	t.Setenv("BROWSER_USE_PROXY_USERNAME", "alice")
	t.Setenv("BROWSER_USE_PROXY_PASSWORD", "s3cret")
	p := ProxyConfig{
		Mode:   " MANUAL ",
		Server: " http://proxy.lan:8080 ",
		Bypass: []string{" localhost ", "", "bad entry", "*.internal"},
	}
	normalizeProxy(&p)
	if p.Mode != ProxyManual || p.Server != "http://proxy.lan:8080" {
		t.Fatalf("normalized = %+v", p)
	}
	if got := strings.Join(p.Bypass, ","); got != "localhost,*.internal" {
		t.Fatalf("bypass = %q", got)
	}
	if p.Username != "alice" || p.Password != "s3cret" {
		t.Fatalf("env credentials = %q / %q", p.Username, p.Password)
	}
}

func TestLoadProxyFromFile(t *testing.T) {
	dir := t.TempDir()
	raw := `{"proxy":{"mode":"manual","server":"127.0.0.1:7890","bypass":["localhost"],"username":"u","password":"p"}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := loadFrom(dir, Default())
	if cfg.Proxy.Mode != ProxyManual || cfg.Proxy.Server != "127.0.0.1:7890" {
		t.Fatalf("proxy = %+v", cfg.Proxy)
	}
	if !cfg.Proxy.HasCredentials() {
		t.Fatal("credentials were lost")
	}
}
