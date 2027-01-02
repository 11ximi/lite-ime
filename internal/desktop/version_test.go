package desktop

import (
	"context"
	"encoding/json"
	"os"
	"strings"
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

// TestVersionReferencesMatchManifest keeps mygo.json, AppVersion, the Makefile
// VERSION fallback and the NSIS APP_VERSION fallback from drifting apart.
func TestVersionReferencesMatchManifest(t *testing.T) {
	raw, err := os.ReadFile("../../mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct{ Version string }
	if err := json.Unmarshal(raw, &manifest); err != nil || manifest.Version == "" {
		t.Fatalf("mygo.json version: %v", err)
	}
	if AppVersion != manifest.Version {
		t.Fatalf("AppVersion %q != manifest %q", AppVersion, manifest.Version)
	}
	makefile, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(makefile), "VERSION ?= "+manifest.Version) {
		t.Fatalf("Makefile VERSION fallback does not mention %s", manifest.Version)
	}
	nsi, err := os.ReadFile("../../installer/lite-ime.nsi")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(nsi), `!define APP_VERSION "`+manifest.Version+`"`) {
		t.Fatalf("installer/lite-ime.nsi APP_VERSION fallback does not mention %s", manifest.Version)
	}
}
