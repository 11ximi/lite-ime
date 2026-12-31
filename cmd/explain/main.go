// Command explain inspects candidate paths without opening the user's dictionary.
package main

import (
	"flag"
	"fmt"
	"log"
	"strings"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func main() {
	path := flag.String("model", "data/lite-ime-v10.lm", "language model")
	limit := flag.Int("n", 10, "number of candidates to show")
	learn := flag.String("learn", "", "simulate explicit selection of this candidate in memory")
	count := flag.Int("count", 1, "number of simulated choices")
	features := flag.Bool("features", false, "print choice-model feature vector")
	flag.Parse()
	if flag.NArg() != 1 || *limit <= 0 || *count < 0 {
		log.Fatal("usage: go run ./cmd/explain [-n 10] [-learn 事件 -count 3] shijian")
	}
	m, err := model.LoadFile(*path)
	if err != nil {
		log.Fatal(err)
	}
	o := engine.DefaultOptions()
	e := engine.New(m, o)
	input := flag.Arg(0)
	cands := e.Decode(input)
	if *learn != "" {
		u, err := userdict.Open("")
		if err != nil {
			log.Fatal(err)
		}
		e.SetUserDict(u)
		found := false
		for _, c := range cands {
			if c.Text == *learn && c.IsFull && len(c.Words) > 0 {
				for range *count {
					e.Commit(c)
				}
				found = true
				break
			}
		}
		if !found {
			log.Fatal("no matching full Chinese candidate")
		}
		cands = e.Decode(input)
	}
	fmt.Printf("input=%s split=%s beam=%d rank_window=%d returned=%d/%d\n", input, strings.Join(e.SplitDisplay(input), "'"), o.BeamWidth, engine.RerankLimit, len(cands), o.MaxCandidates)
	fmt.Println("#\ttext\tpath\tbase\tphrase\trerank\tscore\treading\twords")
	for i, c := range cands[:min(*limit, len(cands))] {
		kind := "full"
		switch {
		case c.IndexFallback:
			kind = "index"
		case !c.IsFull:
			kind = "partial"
		case c.Corrected:
			kind = "typo"
		case len(c.Words) == 0:
			kind = "english"
		case c.Abbreviated:
			kind = "abbrev"
		}
		if c.FromUser {
			kind += "+user"
		}
		fmt.Printf("%d\t%s\t%s\t%.3f\t%+.3f\t%+.3f\t%.3f\t%s\t%s", i+1, c.Text, kind, c.Score-c.RankDelta-c.UserDelta, c.UserDelta, c.RankDelta, c.Score, c.PinyinKey, strings.Join(c.Words, "/"))
		if *features {
			fmt.Printf("\t%.3f", engine.ChoiceFeatures(m, c))
		}
		fmt.Println()
	}
	fmt.Println("base includes path, matching and internal word-pair scores; English, prefix and fallback placement use separate list rules.")
}
