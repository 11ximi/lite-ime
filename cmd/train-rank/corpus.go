package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/11ximi/lite-ime/internal/pinyin"
)

type example struct{ input, target string }

// Keep the selection independent of iteration order and of any development or
// test files. Sample phrases, adjacent tokens and intact clauses so that a
// multi-word path can be a positive example as well as a negative example.
func trainingExamples(raw string, limit int) []example {
	phrases, err := pinyin.LoadPhrasePinyin(filepath.Join(raw, "large_pinyin.txt"))
	check(err)
	chars, err := pinyin.LoadCharPinyin(filepath.Join(raw, "pinyin.txt"))
	check(err)
	rng := rand.New(rand.NewPCG(6, 42))
	var pools [3][]string
	var seen [3]int
	add := func(kind int, s string) {
		seen[kind]++
		if len(pools[kind]) < limit {
			pools[kind] = append(pools[kind], s)
			return
		}
		if k := rng.IntN(seen[kind]); k < limit {
			pools[kind][k] = s
		}
	}
	collect := func(line string) {
		for _, clause := range strings.FieldsFunc(line, func(r rune) bool { return !unicode.Is(unicode.Han, r) }) {
			r := []rune(clause)
			if len(r) >= 3 && len(r) <= 10 {
				add(2, clause)
			}
			var prev string
			for len(r) > 0 {
				n := min(6, len(r))
				for n > 1 && len(phrases[string(r[:n])]) != n {
					n--
				}
				word := string(r[:n])
				r = r[n:]
				if n > 1 || rng.IntN(8) == 0 {
					add(0, word)
				}
				if prev != "" {
					add(1, prev+word)
				}
				prev = word
			}
		}
	}
	read := func(name string, lines int) {
		f, err := os.Open(filepath.Join(raw, name))
		check(err)
		defer f.Close()
		sc := bufio.NewScanner(f)
		if strings.HasSuffix(name, ".gz") {
			gz, err := gzip.NewReader(f)
			check(err)
			defer gz.Close()
			sc = bufio.NewScanner(gz)
		}
		sc.Buffer(nil, 8<<20)
		for i := 0; i < lines && sc.Scan(); i++ {
			switch name {
			case "lccc_train.jsonl.gz":
				var conversation []string
				check(json.Unmarshal(sc.Bytes(), &conversation))
				for _, s := range conversation {
					collect(strings.ReplaceAll(s, " ", ""))
				}
			case "zhihu_10k.json":
				var row struct{ Instruction, Input, Output string }
				check(json.Unmarshal(sc.Bytes(), &row))
				collect(row.Instruction)
				collect(row.Input)
				collect(row.Output)
			default:
				collect(sc.Text())
			}
		}
		check(sc.Err())
	}
	for i := 1; i <= 12; i++ {
		read(fmt.Sprintf("clue_part%d.txt", i), 400)
	}
	read("zhihu_10k.json", 2000)
	read("lccc_train.jsonl.gz", 50000)
	var data []example
	used := map[example]int{}
	for i := 0; i < limit; i++ {
		pool := pools[[]int{0, 0, 1, 2}[i%4]]
		if len(pool) == 0 {
			panic("empty training pool")
		}
		target := pool[rng.IntN(len(pool))]
		s, ok := pinyin.WordToPinyin(target, phrases, chars)
		if !ok || len(s) == 0 {
			continue
		}
		abbr := strings.ReplaceAll(pinyin.InitialKey(s), "'", "")
		var mixed strings.Builder
		for j, syllable := range s {
			if j == 0 || rng.IntN(2) == 0 {
				mixed.WriteString(syllable)
			} else {
				mixed.WriteByte(syllable[0])
			}
		}
		full := strings.Join(s, "")
		inputs := []string{full}
		if abbr != full {
			inputs = append(inputs, abbr)
		}
		if mid := mixed.String(); mid != full && mid != abbr {
			inputs = append(inputs, mid)
		}
		for _, input := range inputs {
			x := example{input, target}
			if used[x] < 3 {
				data = append(data, x)
				used[x]++
			}
		}
	}
	return data
}
