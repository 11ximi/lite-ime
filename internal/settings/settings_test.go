package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)

	cfg, err := st.Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.Scheme != "full" || cfg.PageSize != 5 || !cfg.CommaPeriodPage || !cfg.CtrlSpaceToggle || !cfg.AppAwareMode || cfg.Language != "system" || !cfg.AutoCheckUpdates || cfg.AutoInstallUpdates {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	cfg.Scheme = "xiaohe"
	cfg.Vertical = true
	cfg.PageSize = 7
	cfg.Theme = "dark"
	cfg.Language = "zh-CN"
	cfg.Fuzzy = true
	cfg.EnglishPunctInZh = true
	cfg.FontSize = "large"
	cfg.AutoCheckUpdates = false
	cfg.AutoInstallUpdates = true
	if err := st.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := st.Load()
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	if got != cfg {
		t.Fatalf("roundtrip mismatch:\n got=%+v\nwant=%+v", got, cfg)
	}
}

func TestStoreCorruptBackup(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)
	if err := os.WriteFile(st.Path(), []byte("{broken json"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	cfg, err := st.Load()
	if err == nil {
		t.Fatalf("expected error on corrupt json")
	}
	if cfg != Default() {
		t.Fatalf("expected defaults on corrupt json, got %+v", cfg)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	foundBackup := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), filepath.Base(st.Path())+".corrupt-") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected corrupt backup file in %s, got %v", dir, entries)
	}
}
