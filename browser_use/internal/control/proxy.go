package control

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"browseruse/internal/browser"
	"browseruse/internal/config"
)

// proxyStatus describes the configured proxy and whether the running WebView2
// accepted it. It never returns the username or password.
func proxyStatus(p config.ProxyConfig) map[string]any {
	applied, applyErr := config.ProxyApplyState()
	data := map[string]any{
		"mode":     string(p.Mode),
		"server":   p.DisplayServer(),
		"bypass":   p.Bypass,
		"auth":     p.HasCredentials(),
		"platform": runtime.GOOS,
		"applied":  applied,
		"note":     "proxy settings are applied at startup; restart after editing config.json",
	}
	if p.Mode == config.ProxyManual {
		if u, err := p.ServerURL(); err == nil {
			data["server"] = u.Host
			data["scheme"] = u.Scheme
		} else {
			data["error"] = err.Error()
		}
	} else if p.Mode != config.ProxySystem && p.Mode != config.ProxyDirect {
		data["error"] = "unknown proxy.mode: " + string(p.Mode)
	}
	if applyErr != "" {
		data["apply_error"] = applyErr
	}
	return data
}

// proxyTest makes one request through the configured proxy without involving
// the browser. It proves that a manual proxy accepts connections (and auth)
// before the user restarts WebView2 with the new settings.
func proxyTest(ctx context.Context, p config.ProxyConfig, target string, timeout time.Duration) (map[string]any, error) {
	if strings.TrimSpace(target) == "" {
		target = "https://example.com/"
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return nil, &browser.Error{Code: browser.CodeBadRequest, Message: "proxy test: invalid url " + target}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, &browser.Error{Code: browser.CodeBadRequest, Message: "proxy test: url must be http or https"}
	}

	transport := &http.Transport{
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	label := "direct"
	switch p.Mode {
	case config.ProxySystem:
		transport.Proxy = http.ProxyFromEnvironment
		label = "system"
	case config.ProxyManual:
		pu, err := p.ServerURL()
		if err != nil {
			return nil, &browser.Error{Code: browser.CodeBadRequest, Message: "proxy test: " + err.Error()}
		}
		if strings.EqualFold(pu.Scheme, "socks5") {
			return nil, &browser.Error{
				Code:    browser.CodeUnsupported,
				Message: "proxy test supports HTTP/HTTPS proxies; a SOCKS5 proxy is used by WebView2 but cannot be tested here",
				Hint:    "open a page through the browser to verify SOCKS5",
			}
		}
		if p.HasCredentials() {
			pu.User = url.UserPassword(p.Username, p.Password)
		}
		transport.Proxy = http.ProxyURL(pu)
		label = pu.Host
	}

	client := &http.Client{Transport: transport, Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, &browser.Error{Code: browser.CodeBadRequest, Message: "proxy test: " + err.Error()}
	}
	req.Header.Set("User-Agent", "browser-use proxy-test")
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, proxyTestError(err)
	}
	_, _ = io.CopyN(io.Discard, resp.Body, 1024)
	_ = resp.Body.Close()
	return map[string]any{
		"mode":      string(p.Mode),
		"proxy":     label,
		"url":       target,
		"status":    resp.StatusCode,
		"timing_ms": time.Since(start).Milliseconds(),
	}, nil
}

func proxyTestError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &browser.Error{Code: browser.CodeTimeout, Message: "proxy test: timeout", Hint: "check the proxy address and network"}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &browser.Error{Code: browser.CodeTimeout, Message: "proxy test: timeout", Hint: "check the proxy address and network"}
	}
	return &browser.Error{
		Code:    browser.CodeInternal,
		Message: fmt.Sprintf("proxy test: %v", err),
		Hint:    "check proxy.server, credentials and that the proxy is running",
	}
}
