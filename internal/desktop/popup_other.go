//go:build !windows

package desktop

import "github.com/11ximi/lite-ime/internal/ipc"

// NativeCandidatePopup is a no-op stub on non-Windows platforms where MyGo renders the preview window.
type NativeCandidatePopup struct {
	OnSelectCandidate func(slot int)
	OnPrevPage        func()
	OnNextPage        func()
}

func NewNativeCandidatePopup(vertical bool, fontIdx int, theme, style string) *NativeCandidatePopup {
	return nil
}

func (p *NativeCandidatePopup) SetStyle(vertical bool, fontIdx int, theme, style string) {}
func (p *NativeCandidatePopup) ApplySnapshot(snap ipc.UISnapshot)                        {}
func (p *NativeCandidatePopup) Close()                                                   {}
