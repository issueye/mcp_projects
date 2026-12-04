package browser

import (
	"testing"

	"browseruse/internal/config"

	"github.com/egoist/mygo"
)

func TestProxyAuth(t *testing.T) {
	m := &Manager{cfg: config.Config{Proxy: config.ProxyConfig{
		Mode:     config.ProxyManual,
		Server:   "http://proxy.lan:8080",
		Username: "alice",
		Password: "s3cret",
	}}}
	cases := []struct {
		name string
		req  mygo.AuthRequest
		want mygo.AuthResponse
	}{
		{"webview2 proxy", mygo.AuthRequest{Host: "proxy.lan", Port: 8080, IsProxy: false}, mygo.AuthResponse{Username: "alice", Password: "s3cret"}},
		{"webkit proxy", mygo.AuthRequest{Host: "proxy.lan", Port: 8080, IsProxy: true}, mygo.AuthResponse{Username: "alice", Password: "s3cret"}},
		{"server auth", mygo.AuthRequest{Host: "intranet.example.com", Port: 443, IsProxy: true}, mygo.AuthResponse{}},
		{"other proxy", mygo.AuthRequest{Host: "other.proxy", Port: 8080, IsProxy: true}, mygo.AuthResponse{}},
	}
	for _, c := range cases {
		if got := m.proxyAuth(c.req); got != c.want {
			t.Fatalf("%s = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestProxyAuthOnlyForManualWithCredentials(t *testing.T) {
	m := &Manager{cfg: config.Config{Proxy: config.ProxyConfig{
		Mode:   config.ProxySystem,
		Server: "http://proxy.lan:8080",
	}}}
	if got := m.proxyAuth(mygo.AuthRequest{Host: "proxy.lan", Port: 8080, IsProxy: true}); got != (mygo.AuthResponse{}) {
		t.Fatalf("system mode answered: %+v", got)
	}
	m.cfg.Proxy = config.ProxyConfig{Mode: config.ProxyManual, Server: "http://proxy.lan:8080"}
	if got := m.proxyAuth(mygo.AuthRequest{Host: "proxy.lan", Port: 8080, IsProxy: true}); got != (mygo.AuthResponse{}) {
		t.Fatalf("no credentials answered: %+v", got)
	}
}
