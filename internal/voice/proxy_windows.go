//go:build windows

package voice

import (
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// systemProxy resolves the proxy for a download request: environment variables
// first, then the Windows Internet Settings proxy (WinINet), which Go's
// ProxyFromEnvironment ignores — without it, downloads bypass the local proxy
// and crawl on GitHub.
func systemProxy(req *http.Request) (*url.URL, error) {
	if p, err := http.ProxyFromEnvironment(req); err != nil || p != nil {
		return p, err
	}
	return windowsSystemProxy(), nil
}

func windowsSystemProxy() *url.URL {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return nil
	}
	server, _, err := k.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(server) == "" {
		return nil
	}
	addr := strings.TrimSpace(server)
	if strings.Contains(addr, "=") {
		// Per-protocol form: "http=host:port;https=host:port"
		addr = ""
		var httpAddr string
		for _, part := range strings.Split(server, ";") {
			part = strings.TrimSpace(part)
			lower := strings.ToLower(part)
			switch {
			case strings.HasPrefix(lower, "https="):
				addr = part[len("https="):]
			case strings.HasPrefix(lower, "http=") && httpAddr == "":
				httpAddr = part[len("http="):]
			}
		}
		if addr == "" {
			addr = httpAddr
		}
	}
	if addr == "" {
		return nil
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil {
		return nil
	}
	return u
}
