// Command learn-eval measures explicit preference changes and snapshot costs.
// Only synthetic or in-memory dictionaries are used.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	path := flag.String("model", "data/lite-ime-v10.lm", "language model")
	short := flag.String("short", "testdata/short_words.tsv", "word list")
	limit := flag.Duration("max-p95", 0, "optional limit on post-commit first key latency")
	flag.Parse()
	m, err := model.LoadFile(*path)
	check(err)
	// Keep the pre-optimization v5 candidate pool fixed across ranking changes.
	original := engine.DefaultOptions()
	original.InitialsFallback = false
	original.Rerank.LexicalPrior = 0
	original.Rerank.MissingPairPen = 0
	pool := engine.New(m, original)
	e := engine.New(m, engine.DefaultOptions())
	f, err := os.Open(*short)
	check(err)
	defer f.Close()
	var total, one, five, back int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		cols := strings.Split(sc.Text(), "\t")
		if len(cols) != 3 || strings.HasPrefix(cols[0], "#") {
			continue
		}
		input := cols[1]
		e.SetUserDict(nil)
		c := pool.Decode(input)
		if len(c) < 2 || !c[1].IsFull || utf8.RuneCountInString(c[1].Text) < 2 || len(c[1].WordIDs) != 1 || c[1].PinyinKey == "" {
			continue
		}
		total++
		u, err := userdict.Open("")
		check(err)
		e.SetUserDict(u)
		e.Commit(c[1])
		if e.Decode(input)[0].Text == c[1].Text {
			one++
		}
		for range 4 {
			e.Commit(c[1])
		}
		if e.Decode(input)[0].Text == c[1].Text {
			five++
		}
		for range 5 {
			e.Commit(c[0])
		}
		if e.Decode(input)[0].Text == c[0].Text {
			back++
		}
	}
	check(sc.Err())
	fmt.Printf("eligible=%d changed@1=%d changed@5=%d original@5+5=%d\n", total, one, five, back)
	if total == 0 {
		log.Fatal("no eligible rows")
	}
	dir, err := os.MkdirTemp("", "lite-ime-learning-*")
	check(err)
	defer os.RemoveAll(dir)
	for _, size := range []int{0, 1000, 10000, 20000} {
		p95 := measure(m, e, dir, size)
		if *limit > 0 && p95 > *limit {
			log.Fatalf("first key p95 %s exceeds %s", p95, *limit)
		}
	}
}

func measure(m *model.Model, e *engine.Engine, dir string, size int) time.Duration {
	bi := make(map[string]userdict.BigramEntry, size)
	// Reserve an existing pair so the 20k update measures a full dictionary
	// rather than the smaller table after capacity eviction.
	if size > 0 {
		e.SetUserDict(nil)
		w := e.Decode("wojide")[0].Words
		if len(w) != 2 {
			log.Fatal("expected two-word benchmark fixture")
		}
		bi[w[0]+"\t"+w[1]] = userdict.BigramEntry{Count: 1, LastUsed: time.Now().Unix()}
	}
	for i := 0; len(bi) < size; i++ {
		id := uint32(i + 100)
		bi[m.Word(id)+"\t"+m.Word(id+1)] = userdict.BigramEntry{Count: 1, LastUsed: time.Now().Unix()}
	}
	b, err := json.Marshal(map[string]any{"version": 1, "bigrams": bi})
	check(err)
	path := filepath.Join(dir, "synth.json")
	check(os.WriteFile(path, b, 0600))
	u, err := userdict.Open(path)
	check(err)
	e.SetUserDict(u)
	var worst time.Duration
	for _, input := range []string{"shijian", "wojide"} {
		c := e.Decode(input)[0]
		e.Decode("w")
		var commits, keys []time.Duration
		for range 80 {
			start := time.Now()
			e.Commit(c)
			after := time.Now()
			e.Decode("w")
			end := time.Now()
			commits = append(commits, after.Sub(start))
			keys = append(keys, end.Sub(after))
		}
		slices.Sort(commits)
		slices.Sort(keys)
		fmt.Printf("bigram=%d input=%s commit p50=%v p95=%v first-w p50=%v p95=%v\n", len(u.Snapshot().Bigrams), input, commits[39], commits[75], keys[39], keys[75])
		worst = max(worst, keys[75])
	}
	return worst
}
