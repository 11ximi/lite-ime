// Command train-rank fits a regularized listwise log-linear model on synthetic
// choices from the training corpus, then writes a separate v2 model file.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

// canFullSyllables mirrors the engine's sentence scope guard.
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

// sentenceScope reports whether inference leaves this fully segmented
// multi-word sentence to the trigram model.
func sentenceScope(input string, list []engine.Candidate) bool {
	return len(list) > 0 && len(list[0].WordIDs) > 1 && canFullSyllables(input)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

type item struct {
	base float64
	x    engine.ChoiceVector
}
type group struct {
	list []item
	gold int
}

func choices(m *model.Model, examples []example, workers int) []group {
	e := engine.New(m, engine.DefaultOptions())
	e.WarmUp()
	groups := make([]group, len(examples))
	var wg sync.WaitGroup
	jobs := make(chan int, workers)
	for range workers {
		wg.Go(func() {
			for index := range jobs {
				x := examples[index]
				list := e.Decode(x.input)
				if sentenceScope(x.input, list) {
					continue
				}
				var g group
				g.gold = -1
				for _, c := range list {
					if len(g.list) == engine.RerankLimit || !c.IsFull || c.IndexFallback || c.Corrected {
						break
					}
					if len(c.WordIDs) == 0 {
						continue
					}
					if c.Text == x.target {
						g.gold = len(g.list)
					}
					g.list = append(g.list, item{c.Score, engine.ChoiceFeatures(m, c)})
				}
				if len(g.list) > 1 && g.gold >= 0 {
					groups[index] = g
				}
			}
		})
	}
	for i := range examples {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	keep := groups[:0]
	for _, g := range groups {
		if len(g.list) > 0 {
			keep = append(keep, g)
		}
	}
	return keep
}

// Minimize mean conditional negative log likelihood plus an L2 penalty.
// Scores are in log10 units; subtract the maximum before exponentiating.
func objective(groups []group, weights engine.ChoiceVector, l2 float64, active *engine.ChoiceVector) (float64, engine.ChoiceVector) {
	var grad engine.ChoiceVector
	var loss float64
	for _, g := range groups {
		var scores [engine.RerankLimit]float64
		best := math.Inf(-1)
		for i, c := range g.list {
			scores[i] = (c.base + c.x.Dot(weights[:])) * math.Ln10
			best = max(best, scores[i])
		}
		loss += best - scores[g.gold]
		sum := 0.0
		for i := range g.list {
			scores[i] = math.Exp(scores[i] - best)
			sum += scores[i]
		}
		loss += math.Log(sum)
		for i, c := range g.list {
			d := scores[i] / sum
			if i == g.gold {
				d--
			}
			for j, v := range c.x {
				grad[j] += d * v
			}
		}
	}
	n := float64(len(groups))
	loss /= n
	for j, w := range weights {
		loss += l2 * w * w / 2
		grad[j] = grad[j]*math.Ln10/n + l2*w
		if active != nil && active[j] == 0 {
			grad[j] = 0
		}
	}
	return loss, grad
}

func fit(groups []group, l2 float64, active *engine.ChoiceVector) engine.ChoiceVector {
	var w engine.ChoiceVector
	loss, grad := objective(groups, w, l2, active)
	fmt.Printf("usable=%d initial_loss=%.6f\n", len(groups), loss)
	step := 1.0
	for range 120 {
		next := w
		for j := range next {
			next[j] -= grad[j] * step
		}
		value, d := objective(groups, next, l2, active)
		if value >= loss {
			step *= 0.5
			continue
		}
		improvement := loss - value
		w, loss, grad = next, value, d
		if improvement < 1e-9 {
			break
		}
		step *= 1.25
	}
	fmt.Printf("final_loss=%.6f\n", loss)
	return w
}

func main() {
	path := flag.String("model", "", "unranked training model")
	out := flag.String("out", "", "new output .lm file (must not exist)")
	raw := flag.String("raw", "data/raw", "training sources only")
	count := flag.Int("samples", 20000, "training draws before pinyin expansion")
	workers := flag.Int("workers", runtime.NumCPU(), "parallel decoders")
	l2 := flag.Float64("l2", 0.05, "L2 regularization")
	scale := flag.Float64("scale", 1, "development-selected interpolation strength")
	exclude := flag.String("exclude", "", "comma-separated choice feature names frozen at zero during fitting")
	reuse := flag.String("reuse", "", "reuse weights from another run on the same training model")
	flag.Parse()
	if *path == "" || *out == "" || *workers <= 0 || *count <= 0 || *l2 < 0 || *scale < 0 || *scale > 1 {
		flag.Usage()
		os.Exit(2)
	}
	m, err := model.LoadFile(*path)
	check(err)
	if m.Meta.Rank != nil || m.LexiconLogProb(2) == 0 {
		log.Fatal("expected an unranked model trained with -lexicon-prior")
	}
	var active engine.ChoiceVector
	for i := range active {
		active[i] = 1
	}
	if *exclude != "" {
		for _, name := range strings.Split(*exclude, ",") {
			found := false
			for i, n := range engine.ChoiceFeatureNames {
				if n == name {
					active[i] = 0
					found = true
				}
			}
			if !found {
				log.Fatalf("unknown feature %q", name)
			}
		}
	}
	var rank model.RankModel
	if *reuse != "" {
		other, err := model.LoadFile(*reuse)
		check(err)
		if other.Meta.Rank == nil || other.Meta.Rank.Schema != engine.ChoiceSchema || other.Meta.TrainedAt != m.Meta.TrainedAt {
			log.Fatal("different training model")
		}
		rank = *other.Meta.Rank
	} else {
		data := trainingExamples(*raw, *count)
		fmt.Printf("training queries=%d\n", len(data))
		groups := choices(m, data, *workers)
		if len(groups) == 0 {
			log.Fatal("no usable choices")
		}
		weights := fit(groups, *l2, &active)
		rank = model.RankModel{Schema: engine.ChoiceSchema, Weights: weights[:], Examples: len(groups), Excluded: *exclude}
	}
	rank.Scale = *scale
	check(m.WriteWithRank(*out, rank))
	check(json.NewEncoder(os.Stdout).Encode(rank))
}
