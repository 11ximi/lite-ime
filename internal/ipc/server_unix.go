//go:build !windows

package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
)

// DefaultEndpoint returns a per-user Unix domain socket path for Linux/macOS dev and E2E tests.
func DefaultEndpoint() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "lite-ime.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("lite-ime-%d.sock", os.Getuid()))
}

// NotifyHostWindow is a no-op outside Windows.
func NotifyHostWindow(hwnd uintptr) {}

// RefreshVoiceFocus is only needed for Windows TSF hosts.
func (m *Manager) RefreshVoiceFocus() {}

// Server serves the NDJSON IPC protocol over a Unix domain socket on non-Windows platforms.
type Server struct {
	endpoint string
	mgr      *Manager
}

func NewServer(endpoint string, mgr *Manager) *Server {
	if endpoint == "" {
		endpoint = DefaultEndpoint()
	}
	return &Server{endpoint: endpoint, mgr: mgr}
}

func (s *Server) Endpoint() string { return s.endpoint }

// Serve listens for incoming Unix socket connections until ctx is canceled.
func (s *Server) Serve(ctx context.Context) error {
	_ = os.Remove(s.endpoint)
	if err := os.MkdirAll(filepath.Dir(s.endpoint), 0o700); err != nil {
		return err
	}
	ln, err := net.Listen("unix", s.endpoint)
	if err != nil {
		return err
	}
	defer func() {
		_ = ln.Close()
		_ = os.Remove(s.endpoint)
	}()

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		go func(c net.Conn) {
			defer c.Close()
			serveStream(c, s.mgr)
		}(conn)
	}
}

func serveStream(rw io.ReadWriter, mgr *Manager) {
	sc := bufio.NewScanner(rw)
	sc.Buffer(make([]byte, 4096), 65536)
	enc := json.NewEncoder(rw)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(Response{OK: false, Error: "invalid json"})
			continue
		}
		resp := mgr.Handle(req)
		if err := enc.Encode(resp); err != nil {
			return
		}
	}
}
