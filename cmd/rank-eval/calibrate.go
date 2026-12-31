package main

import (
	"fmt"
	"log"
	"sort"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
)

func canFullSyllables(clean string) bool {
	edges := pinyin.BuildSyllableLattice(clean)
	reach := make([]bool, len(clean)+1)
	reach[0] = true
	for i := range len(clean) {
		if !reach[i] {
			continue
		}
		if clean[i] == '\'' {
			reach[i+1] = true
			continue
		}
		for _, e := range edges[i] {
			if !e.IsPrefix && !e.IsInitial && !e.IsCorrection {
				reach[e.End] = true
			}
		}
	}
	return reach[len(clean)]
}

// Screen interpolation strengths against a fixed first-pass candidate pool.
// English placement, partial choices and typo generation are kept fixed. The
// independent check uses real decoding with the selected model instead.
func calibrateRank(m *model.Model, cases []sample) {
	r := m.Meta.Rank
	if r == nil || r.Schema != engine.ChoiceSchema || len(r.Weights) != len(engine.ChoiceVector{}) {
		log.Fatal("missing trained choice weights")
	}
	base := *m
	base.Meta.Rank = nil
	e := engine.New(&base, engine.DefaultOptions())
	scales := []float64{0, .125, .25, .375, .5, .625, .75, .875, 1}
	domains := map[string][]metrics{}
	for _, tc := range cases {
		if validation(tc.target) || tc.scheme != shuangpin.SchemeFull || tc.kind == "typo" || tc.kind == "en-conflict" {
			continue
		}
		if domains[tc.kind] == nil {
			domains[tc.kind] = make([]metrics, len(scales))
		}
		list := e.Decode(tc.input)
		old := rank(list, tc.target)
		// Match inference: fully segmented multi-word sentences keep the LM order.
		if old > 0 && len(list) > 0 && len(list[0].WordIDs) > 1 && canFullSyllables(tc.input) {
			for j := range scales {
				domains[tc.kind][j].add(old, old)
			}
			continue
		}
		var delta [engine.RerankLimit]float64
		var idx []int
		for i, c := range list {
			if i >= len(delta) || !c.IsFull || c.IndexFallback || c.Corrected {
				break
			}
			if len(c.WordIDs) == 0 {
				continue
			}
			delta[i] = engine.ChoiceFeatures(&base, c).Dot(r.Weights)
			idx = append(idx, i)
		}
		for j, k := range scales {
			pos := old
			for _, i := range idx {
				if i+1 != old {
					continue
				}
				s := list[i].Score + k*delta[i]
				ahead := 0
				for _, h := range idx {
					other := list[h].Score + k*delta[h]
					if other > s || (other == s && h < i) {
						ahead++
					}
				}
				pos = idx[ahead] + 1
			}
			domains[tc.kind][j].add(old, pos)
		}
	}
	var keys []string
	for key := range domains {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for j, k := range scales {
		var n, one, five, good, bad int
		fmt.Printf("scale=%.3f", k)
		for _, key := range keys {
			s := domains[key][j]
			n += s.n
			one += s.one
			five += s.five
			good += s.corrected
			bad += s.broken
			fmt.Printf(" %s=%+d", key, s.corrected-s.broken)
		}
		fmt.Printf(" top1=%d/%d top5=%d corrected=%d broken=%d\n", one, n, five, good, bad)
	}
}
