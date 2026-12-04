package control

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"browseruse/internal/config"
)

func TestProxyToolSpec(t *testing.T) {
	var spec *ToolSpec
	for i := range Tools {
		if Tools[i].Name == "proxy" {
			spec = &Tools[i]
			break
		}
	}
	if spec == nil {
		t.Fatal("工具表缺少 proxy")
	}
	var schema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(spec.Schema, &schema); err != nil {
		t.Fatalf("proxy schema: %v", err)
	}
	got := schema.Properties["action"].Enum
	if len(got) != 2 || got[0] != "status" || got[1] != "test" {
		t.Fatalf("proxy action enum = %v", got)
	}
	if len(schema.Required) != 0 {
		t.Fatalf("proxy 不应有必填参数，得到 %v", schema.Required)
	}
}

func TestProxyStatusHidesCredentials(t *testing.T) {
	config.MarkProxyApplied(true, nil)
	t.Cleanup(func() { config.MarkProxyApplied(false, nil) })
	p := config.ProxyConfig{
		Mode:     config.ProxyManual,
		Server:   "http://proxy.lan:8080",
		Bypass:   []string{"localhost"},
		Username: "alice",
		Password: "s3cret",
	}
	data := proxyStatus(p)
	if data["server"] != "proxy.lan:8080" || data["auth"] != true || data["applied"] != true {
		t.Fatalf("status = %+v", data)
	}
	raw, _ := json.Marshal(data)
	if strings.Contains(string(raw), "alice") || strings.Contains(string(raw), "s3cret") {
		t.Fatalf("status leaked credentials: %s", raw)
	}
}

func TestProxyTestUsesConfiguredProxy(t *testing.T) {
	hit := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		if r.URL.Host != "target.invalid" {
			t.Errorf("proxy saw URL %q", r.URL.String())
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()

	cfg := config.Config{Proxy: config.ProxyConfig{Mode: config.ProxyManual, Server: proxy.URL}}
	data, err := proxyTest(context.Background(), cfg.Proxy, "http://target.invalid/", 5*time.Second)
	if err != nil {
		t.Fatalf("proxyTest: %v", err)
	}
	if !hit {
		t.Fatal("the configured proxy was not used")
	}
	if data["status"] != http.StatusNoContent || data["proxy"] != strings.TrimPrefix(proxy.URL, "http://") {
		t.Fatalf("data = %+v", data)
	}
}

func TestProxyTestSendsCredentials(t *testing.T) {
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cret"))
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Proxy-Authorization"); got != want {
			w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()

	p := config.ProxyConfig{
		Mode:     config.ProxyManual,
		Server:   proxy.URL,
		Username: "alice",
		Password: "s3cret",
	}
	data, err := proxyTest(context.Background(), p, "http://target.invalid/", 5*time.Second)
	if err != nil {
		t.Fatalf("proxyTest: %v", err)
	}
	if data["status"] != http.StatusNoContent {
		t.Fatalf("data = %+v", data)
	}
}

func TestProxyTestRejectsSocks5(t *testing.T) {
	p := config.ProxyConfig{Mode: config.ProxyManual, Server: "socks5://127.0.0.1:1080"}
	if _, err := proxyTest(context.Background(), p, "https://example.com/", time.Second); err == nil {
		t.Fatal("expected an unsupported error for SOCKS5 test")
	}
}
