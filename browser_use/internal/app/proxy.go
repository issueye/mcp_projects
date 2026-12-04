package app

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"

	"browseruse/internal/config"
)

// webview2ArgsEnv is read by the WebView2 loader (and by MyGo when it loads the
// runtime itself); it appends Chromium switches to the browser process.
const webview2ArgsEnv = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"

// applyProxySettings applies the configured proxy before the first WebView2
// environment exists and records the outcome for the UI and the proxy tool.
func applyProxySettings(p config.ProxyConfig) {
	if err := applyProxy(p); err != nil {
		config.MarkProxyApplied(false, err)
		log.Printf("browser-use: proxy: %v", err)
		return
	}
	config.MarkProxyApplied(true, nil)
}

func applyProxy(p config.ProxyConfig) error {
	args, err := p.WebView2Args()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		// System mode: leave the operating system's proxy alone.
		return nil
	}
	if runtime.GOOS != "windows" {
		return fmt.Errorf("proxy mode %q applies to WebView2 on Windows only; macOS/Linux use the system proxy", p.Mode)
	}
	existing := strings.TrimSpace(os.Getenv(webview2ArgsEnv))
	if hasProxySwitch(existing) {
		return fmt.Errorf("%s already contains proxy switches; remove them or let browser-use own them", webview2ArgsEnv)
	}
	return os.Setenv(webview2ArgsEnv, mergeBrowserArgs(existing, args))
}

// hasProxySwitch reports whether args already chooses a proxy, so browser-use
// does not append a second, conflicting switch from the environment.
func hasProxySwitch(args string) bool {
	return strings.Contains(args, "--proxy-server") ||
		strings.Contains(args, "--no-proxy-server") ||
		strings.Contains(args, "--proxy-pac-url")
}

// mergeBrowserArgs appends switches to an existing WEBVIEW2_ADDITIONAL_BROWSER_
// ARGUMENTS value without dropping it.
func mergeBrowserArgs(existing string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	if existing = strings.TrimSpace(existing); existing != "" {
		parts = append(parts, existing)
	}
	for _, arg := range args {
		if arg = strings.TrimSpace(arg); arg != "" {
			parts = append(parts, arg)
		}
	}
	return strings.Join(parts, " ")
}
