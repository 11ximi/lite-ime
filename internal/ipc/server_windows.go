//go:build windows

package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")

	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	procPostMessageW           = user32.NewProc("PostMessageW")
	wmCommitOnce               sync.Once
	wmCommitMsg                uint32
)

// DefaultPipeName returns the per-session Windows Named Pipe path: \\.\pipe\lite-ime-<SessionId>.
func DefaultEndpoint() string {
	var sid uint32
	pid := windows.GetCurrentProcessId()
	_ = windows.ProcessIdToSessionId(pid, &sid)
	return fmt.Sprintf(`\\.\pipe\lite-ime-%d`, sid)
}

// NotifyHostWindow posts a registered Win32 message to the active TSF helper HWND
// so the host UI thread immediately pulls pending mouse-click commits without polling.
func NotifyHostWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	wmCommitOnce.Do(func() {
		name, _ := windows.UTF16PtrFromString("LiteIME_CommitNotify")
		r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(name)))
		wmCommitMsg = uint32(r)
	})
	if wmCommitMsg != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, uintptr(wmCommitMsg), 0, 0)
	}
}

// The TSF message window is distinct from the editor HWND. Both are
// owned by the foreground input thread, including in multi-window apps.
func focusThread() uint32 {
	var info windows.GUIThreadInfo
	info.Size = uint32(unsafe.Sizeof(info))
	if windows.GetGUIThreadInfo(0, &info) != nil || info.Focus == 0 {
		return 0
	}
	tid, _ := windows.GetWindowThreadProcessId(info.Focus, nil)
	return tid
}

func isForegroundHost(hwnd uint64) bool {
	if hwnd == 0 {
		return false
	}
	tid, _ := windows.GetWindowThreadProcessId(windows.HWND(hwnd), nil)
	return tid != 0 && tid == focusThread()
}

// RefreshVoiceFocus asks the current TSF client to report focus again
// when the daemon has missed the original focus event. No text is sent.
func (m *Manager) RefreshVoiceFocus() {
	active, _ := m.ActiveHost()
	if isForegroundHost(active) {
		return
	}
	tid := focusThread()
	if tid == 0 {
		return
	}
	find := user32.NewProc("FindWindowExW")
	class, _ := windows.UTF16PtrFromString("LiteImeTsfMsgWnd")
	const hwndMessage = ^uintptr(2)
	var hwnd uintptr
	for {
		hwnd, _, _ = find.Call(hwndMessage, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return
		}
		if owner, _ := windows.GetWindowThreadProcessId(windows.HWND(hwnd), nil); owner == tid {
			name, _ := windows.UTF16PtrFromString("LiteIME_RefreshFocus")
			msg, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(name)))
			if msg != 0 {
				procPostMessageW.Call(hwnd, msg, 0, 0)
			}
			return
		}
	}
}

// currentUserSIDString returns the interactive user's SID string (e.g. S-1-5-21-...) for pipe ACLs.
func currentUserSIDString() string {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || tu == nil || tu.User.Sid == nil {
		return ""
	}
	return tu.User.Sid.String()
}

// Server serves the NDJSON IPC protocol over a Windows Named Pipe restricted to the current user.
type Server struct {
	endpoint string
	mgr      *Manager
}

func NewServer(endpoint string, mgr *Manager) *Server {
	if endpoint == "" {
		endpoint = DefaultEndpoint()
	}
	mgr.isForeground = isForegroundHost
	return &Server{endpoint: endpoint, mgr: mgr}
}

func (s *Server) Endpoint() string { return s.endpoint }

// Serve listens for incoming Named Pipe clients until ctx is canceled.
func (s *Server) Serve(ctx context.Context) error {
	pipeName, err := windows.UTF16PtrFromString(s.endpoint)
	if err != nil {
		return err
	}

	var sddls []struct {
		label string
		sddl  string
	}
	// Keep the 0.1.x AppContainer-compatible descriptor first: SearchHost and
	// other UWP/high-ZBID hosts run in an AppContainer and cannot open a pipe
	// whose DACL only grants the interactive user SID. The low-IL label plus
	// ALL APPLICATION PACKAGES / ALL RESTRICTED APPLICATION PACKAGES lets those
	// same-user hosts connect while the pipe remains local and session-scoped.
	sddls = append(sddls,
		struct {
			label string
			sddl  string
		}{"appcontainer+low-il", "D:(A;;GRGW;;;SY)(A;;GRGW;;;BA)(A;;GRGW;;;AU)(A;;GRGW;;;WD)(A;;GRGW;;;AC)(A;;GRGW;;;S-1-15-2-2)S:(ML;;NW;;;LW)"},
	)
	if sid := currentUserSIDString(); sid != "" {
		sddls = append(sddls,
			struct {
				label string
				sddl  string
			}{"current-user+appcontainer+low-il", fmt.Sprintf("D:(A;;GRGW;;;SY)(A;;GRGW;;;BA)(A;;GRGW;;;%s)(A;;GRGW;;;AC)(A;;GRGW;;;S-1-15-2-2)S:(ML;;NW;;;LW)", sid)},
			struct {
				label string
				sddl  string
			}{"current-user+low-il", fmt.Sprintf("D:(A;;GRGW;;;SY)(A;;GRGW;;;BA)(A;;GRGW;;;%s)S:(ML;;NW;;;LW)", sid)},
			struct {
				label string
				sddl  string
			}{"current-user", fmt.Sprintf("D:(A;;GRGW;;;SY)(A;;GRGW;;;BA)(A;;GRGW;;;%s)", sid)},
		)
	}
	sddls = append(sddls, struct {
		label string
		sddl  string
	}{"default", ""})

	var activeSA *windows.SecurityAttributes
	var activeLabel string
	var firstHandle windows.Handle
	for _, c := range sddls {
		var sa *windows.SecurityAttributes
		if c.sddl != "" {
			sd, err := windows.SecurityDescriptorFromString(c.sddl)
			if err != nil {
				log.Printf("lite-ime IPC SDDL %s failed: %v", c.label, err)
				continue
			}
			sa = &windows.SecurityAttributes{
				Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
				SecurityDescriptor: sd,
			}
		}
		h, err := windows.CreateNamedPipe(
			pipeName,
			windows.PIPE_ACCESS_DUPLEX,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
			windows.PIPE_UNLIMITED_INSTANCES,
			16384,
			16384,
			100,
			sa,
		)
		if err != nil {
			log.Printf("lite-ime IPC CreateNamedPipe(%s, %s) failed: %v", s.endpoint, c.label, err)
			continue
		}
		activeSA = sa
		activeLabel = c.label
		firstHandle = h
		break
	}
	if firstHandle == 0 || firstHandle == windows.InvalidHandle {
		return fmt.Errorf("CreateNamedPipe(%s) failed for all security descriptors", s.endpoint)
	}
	log.Printf("lite-ime IPC pipe ready: %s (acl=%s)", s.endpoint, activeLabel)

	for {
		if ctx.Err() != nil {
			if firstHandle != 0 && firstHandle != windows.InvalidHandle {
				_ = windows.CloseHandle(firstHandle)
			}
			return ctx.Err()
		}
		var h windows.Handle
		if firstHandle != 0 && firstHandle != windows.InvalidHandle {
			h = firstHandle
			firstHandle = 0
		} else {
			h, err = windows.CreateNamedPipe(
				pipeName,
				windows.PIPE_ACCESS_DUPLEX,
				windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
				windows.PIPE_UNLIMITED_INSTANCES,
				16384,
				16384,
				100,
				activeSA,
			)
			if err != nil {
				return fmt.Errorf("CreateNamedPipe(%s): %w", s.endpoint, err)
			}
		}

		err = windows.ConnectNamedPipe(h, nil)
		if err != nil && err != windows.ERROR_PIPE_CONNECTED {
			_ = windows.CloseHandle(h)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}

		go s.handleClient(h)
	}
}

func (s *Server) handleClient(h windows.Handle) {
	defer func() {
		_ = windows.FlushFileBuffers(h)
		_ = windows.DisconnectNamedPipe(h)
		_ = windows.CloseHandle(h)
	}()
	rw := &pipeHandleRW{h: h}
	serveStream(rw, s.mgr)
}

type pipeHandleRW struct {
	h windows.Handle
}

func (p *pipeHandleRW) Read(b []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(p.h, b, &n, nil)
	if err == windows.ERROR_BROKEN_PIPE || err == windows.ERROR_PIPE_NOT_CONNECTED {
		return int(n), io.EOF
	}
	return int(n), err
}

func (p *pipeHandleRW) Write(b []byte) (int, error) {
	var n uint32
	err := windows.WriteFile(p.h, b, &n, nil)
	return int(n), err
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
