package userdict_test

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/11ximi/lite-ime/internal/userdict"
)

func TestSingleCharDoesNotHijackAndKeyHygiene(t *testing.T) {
	ud, err := userdict.Open("")
	if err != nil {
		t.Fatal(err)
	}

	// Single-char commit must NOT enter byPy/byInit
	ud.RecordCommit("de", "得", []string{"得"})
	if m := ud.LookupByPinyin("de"); len(m) != 0 {
		t.Fatalf("single-char commit should not enter byPy, got %+v", m)
	}
	if m := ud.LookupByInitials("d"); len(m) != 0 {
		t.Fatalf("single-char commit should not enter byInit, got %+v", m)
	}

	// Single-char commit STILL un-demotes a previously demoted character
	ud.DeleteOrDemote("得")
	if ud.DemotePenalty("得") == 0 {
		t.Fatalf("expected non-zero demote penalty after DeleteOrDemote")
	}
	ud.RecordCommit("de", "得", []string{"得"})
	if ud.DemotePenalty("得") != 0 {
		t.Fatalf("expected single-char commit to un-demote 得")
	}

	// Abbreviated non-canonical key (e.g. "w'ji'de") must NOT pollute byPy, only byInit ("w'j'd")
	ud.RecordCommit("w'ji'de", "我记得", []string{"我", "记得"})
	if m := ud.LookupByPinyin("w'ji'de"); len(m) != 0 {
		t.Fatalf("non-canonical key should not pollute byPy, got %+v", m)
	}
	if m := ud.LookupByInitials("w'j'd"); len(m) != 1 || m[0].Text != "我记得" {
		t.Fatalf("expected byInit['w\\'j\\'d'] to contain 我记得, got %+v", m)
	}

	// Canonical full-syllable key populates BOTH byPy and byInit
	ud.RecordCommit("wo'ji'de", "我记得", []string{"我", "记得"})
	if m := ud.LookupByPinyin("wo'ji'de"); len(m) != 1 || m[0].Text != "我记得" {
		t.Fatalf("expected byPy['wo\\'ji\\'de'] to contain 我记得, got %+v", m)
	}

	// Prefix lookup finds "wo'ji'de" from "wo'ji'd", but excludes exact "wo'ji'de"
	if m := ud.LookupByPrefix("wo'ji'd"); len(m) != 1 || m[0].Text != "我记得" {
		t.Fatalf("expected LookupByPrefix('wo\\'ji\\'d') -> 我记得, got %+v", m)
	}
	if m := ud.LookupByPrefix("wo'ji'de"); len(m) != 0 {
		t.Fatalf("LookupByPrefix must exclude exact match, got %+v", m)
	}
}

func TestConcurrentReadWriteAndSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "userdict.json")
	ud, err := userdict.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ud.AddCustomPhrase("ce'shi", "测试自定义")

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				ud.RecordCommit("ce'shi", fmt.Sprintf("词条%d", (id*100+i)%20), []string{"词条", "测试"})
				_ = ud.LookupByPinyin("ce'shi")
				_ = ud.LookupByPrefix("ce's")
				_ = ud.Snapshot()
				if i%25 == 0 {
					_ = ud.Save()
				}
			}
		}(g)
	}
	wg.Wait()
	if err := ud.Save(); err != nil {
		t.Fatalf("final Save failed: %v", err)
	}

	// Re-open from disk and confirm pinned entry survived
	ud2, err := userdict.Open(path)
	if err != nil {
		t.Fatalf("re-open failed: %v", err)
	}
	m := ud2.LookupByPinyin("ce'shi")
	found := false
	for _, item := range m {
		if item.Text == "测试自定义" && item.Pinned {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected pinned entry to persist across Save/Open, got %+v", m)
	}
}

func BenchmarkLookupByPrefix10k(b *testing.B) {
	ud, _ := userdict.Open("")
	syls := []string{"ce", "shi", "wo", "ji", "de", "ni", "hao", "zhong", "guo", "ren", "da", "xiao", "kai", "fa", "xi", "tong"}
	for i := 0; i < 10000; i++ {
		k := fmt.Sprintf("%s'%s'%s", syls[i%len(syls)], syls[(i/16)%len(syls)], syls[(i/256)%len(syls)])
		ud.RecordCommit(k, fmt.Sprintf("词%05d", i), nil)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ud.LookupByPrefix("ce'shi'w")
	}
}
