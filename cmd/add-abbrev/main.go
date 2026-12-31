// Command add-abbrev enriches an existing v2 model with a compact shorthand
// dictionary in its metadata trailer. It never changes base LM tables.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	"github.com/11ximi/lite-ime/internal/model"
)

func main() {
	modelPath := flag.String("model", "data/lite-ime-v8.lm", "input .lm model")
	outPath := flag.String("out", "", "output .lm path (must not exist)")
	dictPath := flag.String("dict", "data/raw/wanxiang/abbrev.dict.yaml", "Wanxiang shorthand dictionary")
	flag.Parse()
	if *outPath == "" {
		flag.Usage()
		os.Exit(2)
	}
	m, err := model.LoadFile(*modelPath)
	if err != nil {
		log.Fatal(err)
	}
	byWord := make(map[string]uint32, m.VocabCount)
	for id := uint32(2); id < m.VocabCount; id++ {
		if w := m.Word(id); w != "" {
			byWord[w] = id
		}
	}
	order := make(map[string][]uint32)
	extra := make(map[string][]string)
	seen := make(map[string]map[string]bool)
	seenExtra := make(map[string]map[string]bool)
	f, err := os.Open(*dictPath)
	if err != nil {
		log.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	entries, extraEntries, skipped := 0, 0, 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' || !strings.Contains(line, "\t") {
			continue
		}
		p := strings.Split(line, "\t")
		if len(p) < 2 {
			continue
		}
		word := strings.TrimSpace(p[0])
		code := strings.ToLower(strings.TrimSpace(p[1]))
		if len(code) < 2 || len(code) > 4 {
			continue
		}
		valid := true
		for i := 0; i < len(code); i++ {
			if code[i] < 'a' || code[i] > 'z' {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		rs := []rune(word)
		if len(rs) < 2 || len(rs) > 4 {
			continue
		}
		for _, r := range rs {
			if r < 0x4e00 || r > 0x9fff {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		id, ok := byWord[word]
		if !ok {
			if seenExtra[code] == nil {
				seenExtra[code] = map[string]bool{}
			}
			if !seenExtra[code][word] {
				seenExtra[code][word] = true
				extra[code] = append(extra[code], word)
				extraEntries++
			}
			skipped++
			continue
		}
		if seen[code] == nil {
			seen[code] = map[string]bool{}
		}
		if seen[code][word] {
			continue
		}
		seen[code][word] = true
		order[code] = append(order[code], id)
		entries++
	}
	f.Close()
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}
	for code, ids := range order {
		sort.SliceStable(ids, func(i, j int) bool {
			a, _ := m.Unigram(ids[i])
			b, _ := m.Unigram(ids[j])
			return a > b
		})
		order[code] = ids
	}
	meta := m.Meta
	meta.Abbreviations = order
	meta.AbbrevExtra = extra
	if err := m.WriteWithMeta(*outPath, meta); err != nil {
		log.Fatal(err)
	}
	fi, _ := os.Stat(*outPath)
	fmt.Printf("abbrev codes=%d inVocab=%d extraWords=%d notInVocab=%d model=%.2fMB\n", len(order), entries, extraEntries, skipped, float64(fi.Size())/1024/1024)
}
