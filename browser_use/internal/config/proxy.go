package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// ProxyMode selects how the browser reaches the network.
type ProxyMode string

const (
	// ProxySystem follows the operating system's proxy settings (the default).
	ProxySystem ProxyMode = "system"
	// ProxyDirect bypasses every proxy for the browser.
	ProxyDirect ProxyMode = "direct"
	// ProxyManual sends the browser through Server (HTTP, HTTPS or SOCKS5).
	ProxyManual ProxyMode = "manual"
)

// ProxyConfig configures the browser's network proxy. Manual and direct modes
// are applied to WebView2 at startup on Windows; macOS and Linux keep the
// system proxy. Chromium's WebView2 environment is process-wide, so one proxy
// serves every tab and a change needs a restart.
type ProxyConfig struct {
	Mode     ProxyMode `json:"mode"`
	Server   string    `json:"server,omitempty"`
	Bypass   []string  `json:"bypass,omitempty"`
	Username string    `json:"username,omitempty"`
	Password string    `json:"password,omitempty"`
}

// HasCredentials reports whether a proxy username or password is configured.
// An empty pair leaves the platform's own proxy sign-in dialog available.
func (p ProxyConfig) HasCredentials() bool {
	return p.Username != "" || p.Password != ""
}

// ServerURL parses Server, adding http:// when the scheme is omitted. Credentials
// must use Username/Password: a URL with userinfo is rejected so it cannot leak
// into browser arguments or logs.
func (p ProxyConfig) ServerURL() (*url.URL, error) {
	raw := strings.TrimSpace(p.Server)
	if raw == "" {
		return nil, errors.New("proxy.server is empty")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("proxy.server: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5":
	default:
		return nil, fmt.Errorf("proxy.server: unsupported scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("proxy.server: host is empty")
	}
	if u.User != nil {
		return nil, errors.New("proxy.server: put the username and password in username/password, not in the URL")
	}
	if u.Path != "" && u.Path != "/" {
		return nil, errors.New("proxy.server: a proxy URL has no path")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("proxy.server: a proxy URL has no query or fragment")
	}
	return u, nil
}

// DisplayServer is the host:port shown to people and models, without a scheme
// or credentials.
func (p ProxyConfig) DisplayServer() string {
	u, err := p.ServerURL()
	if err != nil {
		return strings.TrimSpace(p.Server)
	}
	return u.Host
}

// BypassList is the Chromium --proxy-bypass-list value; empty means the browser's
// own default (loopback is bypassed implicitly).
func (p ProxyConfig) BypassList() string {
	clean := make([]string, 0, len(p.Bypass))
	for _, entry := range p.Bypass {
		if entry = strings.TrimSpace(entry); entry != "" {
			clean = append(clean, entry)
		}
	}
	return strings.Join(clean, ";")
}

// WebView2Args returns the Chromium switches that apply p to WebView2. System
// mode returns none, direct returns --no-proxy-server, and manual returns
// --proxy-server plus an optional --proxy-bypass-list.
func (p ProxyConfig) WebView2Args() ([]string, error) {
	switch p.Mode {
	case ProxySystem:
		return nil, nil
	case ProxyDirect:
		return []string{"--no-proxy-server"}, nil
	case ProxyManual:
		u, err := p.ServerURL()
		if err != nil {
			return nil, err
		}
		args := []string{"--proxy-server=" + u.String()}
		if bypass := p.BypassList(); bypass != "" {
			args = append(args, "--proxy-bypass-list="+bypass)
		}
		return args, nil
	}
	return nil, fmt.Errorf("proxy.mode: unknown mode %q", p.Mode)
}

// HostPort returns the proxy host and port for authentication matching. A URL
// without an explicit port gets the scheme's default.
func (p ProxyConfig) HostPort() (host string, port int, err error) {
	u, err := p.ServerURL()
	if err != nil {
		return "", 0, err
	}
	host = u.Hostname()
	if raw := u.Port(); raw != "" {
		n, convErr := strconv.Atoi(raw)
		if convErr != nil {
			return "", 0, fmt.Errorf("proxy.server: port: %w", convErr)
		}
		port = n
		return host, port, nil
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		port = 443
	case "socks5":
		port = 1080
	default:
		port = 80
	}
	return host, port, nil
}

// normalizeProxy fills defaults and validates the shape without dropping the
// user's intent: an invalid manual server is left in place so status can report
// it instead of silently browsing direct.
func normalizeProxy(p *ProxyConfig) {
	p.Mode = ProxyMode(strings.ToLower(strings.TrimSpace(string(p.Mode))))
	switch p.Mode {
	case "":
		p.Mode = ProxySystem
	case ProxySystem, ProxyDirect, ProxyManual:
	default:
		// Keep an unknown mode so WebView2Args and proxy status can report it
		// instead of silently falling back to the system proxy.
	}
	p.Server = strings.TrimSpace(p.Server)
	p.Username = strings.TrimSpace(p.Username)

	clean := p.Bypass[:0]
	for _, entry := range p.Bypass {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		// Chromium separates the list with ';' and splits each argument on
		// whitespace; reject both so a config cannot smuggle extra switches.
		if strings.ContainsAny(entry, ";\t\r\n ") {
			continue
		}
		clean = append(clean, entry)
	}
	p.Bypass = clean

	// Credentials can stay out of config.json, where they would be copied and
	// backed up with it.
	if v, ok := os.LookupEnv("BROWSER_USE_PROXY_USERNAME"); ok {
		p.Username = v
	}
	if v, ok := os.LookupEnv("BROWSER_USE_PROXY_PASSWORD"); ok {
		p.Password = v
	}
}
