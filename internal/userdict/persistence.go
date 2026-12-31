package userdict

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-kit/atomicfile"
)

type diskFormat struct {
	Version int                    `json:"version"`
	Entries []Entry                `json:"entries"`
	Bigrams map[string]BigramEntry `json:"bigrams,omitempty"`
	Demoted map[string]int64       `json:"demoted,omitempty"` // surface text -> unix ts
}

// Open loads an existing userdict JSON file (or creates an empty store if missing).
// Pass path == "" for an in-memory store (e.g. tests).
func Open(path string) (*Store, error) {
	s := &Store{
		path:    path,
		byPy:    make(map[string][]*Entry, 256),
		byInit:  make(map[string][]*Entry, 256),
		byPair:  make(map[string]*Entry, 256),
		bigrams: make(map[string]BigramEntry, 256),
		demoted: make(map[string]int64, 32),
	}
	s.version.Store(1)
	if path == "" {
		s.snap.Store(&DecodeSnapshot{Version: 1})
		return s, nil
	}
	b, err := atomicfile.ReadLimited(path, maxUserDictBytes)
	if err != nil {
		if os.IsNotExist(err) {
			s.snap.Store(&DecodeSnapshot{Version: 1})
			return s, nil
		}
		return nil, err
	}
	var df diskFormat
	if err := json.Unmarshal(b, &df); err != nil {
		_, _ = atomicfile.BackupCorrupt(path)
		return nil, err
	}
	for _, e := range df.Entries {
		// Drop legacy single-char entries unless explicitly pinned so single chars never hijack #1.
		if !e.Pinned && len([]rune(e.Text)) < 2 {
			continue
		}
		ec := e
		s.indexEntryLocked(&ec)
	}
	if df.Bigrams != nil {
		s.bigrams = df.Bigrams
	}
	if df.Demoted != nil {
		s.demoted = df.Demoted
	}
	s.rebuildSnapshotLocked()
	return s, nil
}

// Save atomically persists the user dictionary to disk.
// JSON marshaling and file I/O run OUTSIDE the write lock so live typing never stalls.
func (s *Store) Save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	if s.path == "" || !s.dirty {
		s.mu.Unlock()
		return nil
	}
	path := s.path
	entries := make([]Entry, 0, len(s.byPair))
	for _, e := range s.byPair {
		entries = append(entries, *e)
	}
	biCopy := make(map[string]BigramEntry, len(s.bigrams))
	for k, v := range s.bigrams {
		biCopy[k] = v
	}
	demCopy := make(map[string]int64, len(s.demoted))
	for k, v := range s.demoted {
		demCopy[k] = v
	}
	s.dirty = false
	s.mu.Unlock()

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Count != entries[j].Count {
			return entries[i].Count > entries[j].Count
		}
		return entries[i].Text < entries[j].Text
	})
	df := diskFormat{
		Version: 1,
		Entries: entries,
		Bigrams: biCopy,
		Demoted: demCopy,
	}
	if err := atomicfile.WriteJSONWith(path, df, atomicfile.Options{
		DirPerm:  0o755,
		FilePerm: 0o644,
	}); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

// ExportTSV writes user entries as "text\tpinyin\tcount" for backup or sharing.
func (s *Store) ExportTSV(path string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, e := range s.byPair {
		fmt.Fprintf(w, "%s\t%s\t%d\n", e.Text, e.PinyinKey, e.Count)
	}
	return w.Flush()
}

// ImportTSV imports entries formatted as "text\tpinyin[\tcount]".
func (s *Store) ImportTSV(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	now := time.Now().Unix()
	imported := 0
	s.mu.Lock()
	defer s.mu.Unlock()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		text := strings.TrimSpace(parts[0])
		py := strings.ReplaceAll(strings.TrimSpace(parts[1]), " ", "'")
		cnt := 1
		if len(parts) >= 3 {
			if c, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && c > 0 {
				cnt = c
			}
		}
		if text == "" || py == "" || len([]rune(text)) < 2 {
			continue
		}
		pk := py + "\t" + text
		if e, ok := s.byPair[pk]; ok {
			e.Count += cnt
			e.LastUsed = now
		} else {
			s.indexEntryLocked(&Entry{
				PinyinKey: py,
				InitKey:   pinyin.InitialKey(strings.Split(py, "'")),
				Text:      text,
				Count:     cnt,
				LastUsed:  now,
			})
		}
		imported++
		s.dirty = true
	}
	if imported > 0 {
		s.evictIfNeededLocked(now)
		s.rebuildSnapshotLocked()
	}
	return imported, sc.Err()
}
