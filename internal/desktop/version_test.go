package desktop

import (
	"context"
	"testing"

	kitupdater "github.com/11ximi/lite-kit/updater"
)

type disabledUpdateProvider struct{}

func (disabledUpdateProvider) Enabled() bool                                        { return false }
func (disabledUpdateProvider) Check(context.Context) (*kitupdater.Candidate, error) { return nil, nil }
func (disabledUpdateProvider) RolledBack() string                                   { return "" }

func TestStateVersionText(t *testing.T) {
	st := NewState()
	if got := st.VersionText(); got != AppVersion {
		t.Fatalf("default VersionText = %q, want %q", got, AppVersion)
	}
	st.Version = "9.9.9"
	if got := st.VersionText(); got != "9.9.9" {
		t.Fatalf("runtime VersionText = %q, want 9.9.9", got)
	}
}

func TestManualCheckShowsFeedbackWhenDisabled(t *testing.T) {
	st := NewState()
	u := NewUpdateController(st, disabledUpdateProvider{}, "0.0.0", "amd64", nil, nil)
	u.CheckManual()
	if st.Toast.Peek() == "" || !st.ToastErr.Peek() {
		t.Fatalf("disabled manual check should show error toast, got toast=%q err=%v", st.Toast.Peek(), st.ToastErr.Peek())
	}
}
