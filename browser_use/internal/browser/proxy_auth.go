package browser

import (
	"strings"

	"browseruse/internal/config"

	"github.com/egoist/mygo"
)

// proxyAuth answers a proxy authentication challenge with the configured manual
// proxy credentials. Server challenges (or a proxy other than the configured
// one) are left to the platform's sign-in dialog.
//
// WebView2 reports IsProxy=false and puts the proxy's host/port in Host/Port;
// WKWebView and WebKitGTK set IsProxy. Matching the host covers both.
func (m *Manager) proxyAuth(req mygo.AuthRequest) mygo.AuthResponse {
	p := m.cfg.Proxy
	if p.Mode != config.ProxyManual || !p.HasCredentials() {
		return mygo.AuthResponse{}
	}
	host, port, err := p.HostPort()
	if err != nil || host == "" {
		return mygo.AuthResponse{}
	}
	if req.Host != "" && !strings.EqualFold(strings.Trim(req.Host, "[]"), host) {
		return mygo.AuthResponse{}
	}
	if req.Port != 0 && port != 0 && req.Port != port {
		return mygo.AuthResponse{}
	}
	return mygo.AuthResponse{Username: p.Username, Password: p.Password}
}
