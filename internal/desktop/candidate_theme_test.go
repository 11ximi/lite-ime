package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/11ximi/lite-ime/internal/ipc"
	"github.com/11ximi/lite-ime/internal/settings"
)

func TestCandidateThemeRegistry(t *testing.T) {
	themes := candidateThemes()
	if len(themes) < 3 {
		t.Fatalf("expected at least 3 candidate themes, got %d", len(themes))
	}
	seen := map[string]bool{}
	for _, th := range themes {
		if th.ID == "" || seen[th.ID] {
			t.Fatalf("duplicate or empty theme id: %q", th.ID)
		}
		seen[th.ID] = true
		if th.Label == "" || th.Description == "" {
			t.Fatalf("theme %q missing label/description", th.ID)
		}
		if th.Dark == th.Light {
			t.Fatalf("theme %q should define distinct light and dark palettes", th.ID)
		}
		if th.Radius <= 0 || th.PillRadius <= 0 || th.PadX <= 0 || th.ItemPadL <= 0 {
			t.Fatalf("theme %q has invalid geometry: %+v", th.ID, th)
		}
	}
	for _, want := range []string{settings.CandidateThemeDefault, settings.CandidateThemeClassic, settings.CandidateThemeMono} {
		if !seen[want] {
			t.Fatalf("candidate themes missing %q", want)
		}
	}
	if got := candidateThemeFor("does-not-exist"); got.ID != settings.CandidateThemeDefault {
		t.Fatalf("unknown theme fell back to %q, want %q", got.ID, settings.CandidateThemeDefault)
	}
	fresh, classic := candidateThemeFor(settings.CandidateThemeDefault), candidateThemeFor(settings.CandidateThemeClassic)
	if fresh.AccentBar {
		t.Fatal("fresh theme should select with a soft pill, not an accent bar")
	}
	if !classic.AccentBar {
		t.Fatal("classic theme should keep the accent bar")
	}
	if fresh.Light.ActiveBg == classic.Light.ActiveBg || fresh.Light.TextActive == classic.Light.TextActive {
		t.Fatal("fresh theme should have its own selection palette")
	}
}

func TestCandidateThemeConfigRoundTrip(t *testing.T) {
	st := NewState()
	cfg := settings.Default()
	cfg.CandidateTheme = settings.CandidateThemeMono
	cfg.AccentColor = "#5e8bff"
	cfg.FontFamily = "Segoe UI"
	cfg.VoiceCopyToClipboard = true
	st.ApplyConfig(cfg)
	if got := st.CandidateTheme.Peek(); got != settings.CandidateThemeMono {
		t.Fatalf("ApplyConfig candidate theme = %q, want minimal", got)
	}
	got := st.ToConfig()
	if got.CandidateTheme != settings.CandidateThemeMono || got.AccentColor != "#5e8bff" || got.FontFamily != "Segoe UI" || !got.VoiceCopyToClipboard {
		t.Fatalf("ToConfig appearance roundtrip = %+v", got)
	}
}

func TestCandidateViewSupportsThemes(t *testing.T) {
	ui.TakeTurn(t)
	st := NewState()
	st.ApplySnapshot(ipc.UISnapshot{Visible: true, Preedit: "ni hao", Candidates: []string{"你好", "泥嚎"}, TotalPages: 1, Mode: "zh"})
	tt := ui.NewTester(func() { CandidateView(st) }, 560, 100)
	defer tt.Close()
	for _, id := range []string{settings.CandidateThemeDefault, settings.CandidateThemeClassic, settings.CandidateThemeMono} {
		st.CandidateTheme.Set(id)
		tt.Frame()
		if !tt.HasText("你好") {
			t.Fatalf("theme %s lost candidate text: %v", id, tt.Texts())
		}
	}
	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("untracked reads: %+v", got)
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Fatalf("owned writes: %+v", got)
	}
}

func TestUndoIgnoredAfterNewerChanges(t *testing.T) {
	st := NewState()
	stillValid := true
	restored := false
	st.beginUndo(func() bool { return stillValid }, func() { restored = true })
	stillValid = false
	st.UndoLastRestore()
	if restored {
		t.Fatal("stale undo must not overwrite newer edits")
	}
	if st.CanUndo.Peek() {
		t.Fatal("undo bar should clear after a stale undo attempt")
	}
}
