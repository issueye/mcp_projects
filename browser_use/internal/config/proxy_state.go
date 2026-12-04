package config

import "sync"

// proxyState is the result of applying ProxyConfig to the browser at startup.
// The proxy tool reports it so a user can tell "configured" from "the running
// WebView2 process actually uses it".
var proxyState struct {
	mu      sync.RWMutex
	applied bool
	err     string
}

// MarkProxyApplied records whether the startup proxy settings reached WebView2.
// MarkProxyApplied(false, err) makes the UI and the proxy tool surface err.
func MarkProxyApplied(applied bool, err error) {
	proxyState.mu.Lock()
	proxyState.applied = applied
	proxyState.err = ""
	if err != nil {
		proxyState.err = err.Error()
	}
	proxyState.mu.Unlock()
}

// ProxyApplyState returns the startup outcome. applied is false when the
// platform or an existing WebView2 argument prevented the configuration.
func ProxyApplyState() (applied bool, err string) {
	proxyState.mu.RLock()
	defer proxyState.mu.RUnlock()
	return proxyState.applied, proxyState.err
}
