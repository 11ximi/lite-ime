# Hard / everyday evaluation — results (2026-12-31)

Model: `data/lite-ime-v6.lm` (58.63 MB) vs `data/lite-ime-v5.lm`.
Corpus: `clauses.tsv` (2,387 clauses / 1,780 groups / 16 source buckets) and
`entities.tsv` (768 items). See `SOURCES.md` for provenance and label limits.

Command: `go run ./cmd/hard-eval -model data/lite-ime-v6.lm -examples 5`
(also run against v5). These are synthetic-label diagnostics, not human logs.
Do not fit parameters on this snapshot.

## How to read the numbers

- **Top-1 / Top-5 / Top-45**: exact complete Chinese candidate at that rank.
  Top-45 is the full default candidate list; rank 0 means absent from all 45.
- **Char**: character accuracy (1 − Levenshtein edit distance / target length)
  of the Top-1 candidate. It can be high while exact Top-1 is low because one
  character error invalidates the whole clause.
- **Word-chunk mode**: the clause is segmented into word-based chunks (jieba
  Viterbi, merged up to 4 Hanzi) and each chunk is decoded independently, as a
  user pressing space after each word/phrase. This drops the previous commit
  from context, which matches the engine's no-cross-commit design.
- **Fixed 2-char mode**: every 2 Hanzi are committed independently, regardless
  of word boundaries.
- **Pure initials / mixed initials**: on each word chunk, take first letters of
  all syllables, or full first syllable + first letters of the rest.
- **Typo**: swap one adjacent pair of letters in the full pinyin of each word
  chunk; target must still be Top-1 (or Top-5 / in Top-45).

## Main results (v6 after the first optimization round)

| Scenario | n | Top-1 | Top-5 | Top-45 | Char | p50 / p95 / p99 |
|---|---:|---:|---:|---:|---:|---:|
| Full clause pinyin | 2,387 | **66.74%** | 78.34% | 82.99% | 91.30% | 2.60 / 7.22 / 10.46 ms |
| Multi-clause sentence pinyin | 1,624 | 58.81% | 69.64% | 74.08% | 91.06% | 2.85 / 8.98 / 12.99 ms |
| Word-chunk phrase-by-phrase | 6,291 | 77.01% | 91.35% | 97.14% | 88.20% | — |
| Reconstructed sentence after word chunks | 2,387 | **57.5% exact** | — | — | 88.20% | — |
| Fixed 2-char chunk typing | 10,688 | 52.94% | 76.22% | 94.62% | 63.18% | — |
| Reconstructed sentence after fixed 2-char chunks | 2,387 | **25.6% exact** | — | — | 63.18% | — |
| Word-chunk phrase-by-phrase + limited context | 6,291 | **77.68%** | 91.85% | 97.14% | 88.81% | — |
| Reconstructed sentence after word chunks + context | 2,387 | **58.44% exact** | — | — | 88.81% | — |
| Fixed 2-char chunk typing + limited context | 10,688 | **54.01%** | 76.72% | 94.62% | 64.86% | — |
| Reconstructed sentence after fixed 2-char chunks + context | 2,387 | **27.11% exact** | — | — | 64.86% | — |
| Clean word chunk (reference) | 6,289 | 77.01% | 91.35% | 97.14% | 88.20% | — |
| One adjacent-letter swap on word chunk | 6,289 | **73.14%** | 87.25% | 88.89% | 85.36% | — |
| Pure initials on word chunks | 6,063 | 15.92% | 30.86% | 52.35% | ~24% | — |
| First-full + initials on word chunks | 6,044 | 33.72% | 54.14% | 68.50% | ~50% | — |

### By domain (full clause, v6)

| Domain | n | Top-1 | Top-5 | Top-45 | Char |
|---|---:|---:|---:|---:|---:|
| Tech README/issues/Q&A | 699 | 75.54% | 86.84% | 89.70% | 93.00% |
| Social posts/reviews | 723 | 71.23% | 82.57% | 88.93% | 93.37% |
| Medical Q&A | 320 | 58.75% | 69.38% | 73.44% | 91.74% |
| Current news | 265 | 58.49% | 69.06% | 74.72% | 90.00% |
| Wikipedia / encyclopedia | 380 | **54.47%** | 68.68% | 73.16% | 86.00% |

### By clause length (full clause)

| Hanzi chars | n | Top-1 | Top-5 | Top-45 | Char |
|---|---:|---:|---:|---:|---:|
| 2–4 | 698 | 78.08% | 91.40% | 96.56% | 87.38% |
| 5–8 | 708 | 70.06% | 84.18% | 90.54% | 91.21% |
| 9–14 | 643 | 62.67% | 72.94% | 76.52% | 92.50% |
| 15–24 | 303 | 46.86% | 52.48% | 54.79% | 92.21% |
| 25+ | 35 | **20.00%** | 22.86% | 22.86% | 86.74% |

### Entities (v6 after optimization)

| Kind | n | Top-1 | Top-5 | Top-45 |
|---|---:|---:|---:|---:|
| Places (`wanxiang diming`) | 299 | 32.78% | 55.52% | 74.92% |
| Personal names (`Chinese-Names-Corpus`) | 220 | **7.27%** | 22.73% | 61.82% |
| Shorthand codes (`wanxiang abbrev`) | 249 | 8.84% | 27.71% | 52.61% |
| Places by pure initials | 299 | 1.67% | 4.01% | 10.03% |
| Personal names by pure initials | 220 | **0.00%** | 0.00% | 0.00% |

## First optimization round: before → after (same v6 model)

The engine fixes in this round were candidate-list recall for long inputs and
single-transposition recovery for parseable short inputs.

| Metric | Before | After |
|---|---:|---:|
| Full-clause Top-1 | 66.78% | 66.74% |
| Full-clause Top-45 | 80.18% | **82.99%** |
| Multi-clause Top-45 | 71.06% | **74.08%** |
| Word-chunk Top-45 | 94.12% | **97.14%** |
| Typo Top-1 | 63.06% | **73.14%** |
| Typo Top-5 | 74.77% | **87.25%** |
| Typo broken clean-Top-1 chunks | 878/6289 (13.96%) | **246/6289 (3.91%)** |
| Name Top-45 | 35.00% | **61.82%** |
| Place Top-45 | 63.21% | **74.92%** |
| Full-clause p50 / p99 | 1.97 / 8.23 ms | 2.60 / 10.46 ms |

What changed:

1. **Full-candidate pagination for long input.** The old `assembleCandidates`
   kept only 8 full candidates for any input with >2 syllables and >6 bytes,
   then filled the rest with prefix fragments. For 3+ syllable words/sentences
   this hid otherwise valid complete candidates. Long full-pinyin inputs now
   keep a one-slot prefix reserve and expose up to 44 full candidates,
   which is why Top-45 recall rises while Top-1 stays essentially unchanged.
   (`internal/engine/candidate.go`)
2. **Typo recovery for parseable short words.** The old recovery only triggered
   when the entire input could not be segmented. Adjacent transpositions often
   remain segmentable as odd syllables (e.g. `zhegexioaguo` → `zhe'ge'xi'o'a'guo`,
   `yibanoyu` → `yi'ban'o'yu`, `zhiliede` → `zhi'lie'de`), so the correct path
   was never considered. Short word-sized inputs (4–16 bytes) now also try
   single transpositions with the existing conservative `-1.95` penalty, while
   unsegmentable longer inputs keep the old recovery. This raises typo Top-1 by
   ~10 points and cuts clean-top1 breakage from 14% to 3.9%, with roughly
   +0.5 ms p50 and +1–3 ms p99 latency cost. (`internal/engine/engine.go`)
3. Adds regression tests `TestTypoRecoveryForSegmentableWords` and
   `TestLongInputStillOffersFullCandidatePages`.

### Larger-model experiment (rejected, not shipped)

`v7vocab` (250k vocab, 62.04 MB) gave essentially no hard-set change.
`v7wide` (250k vocab + wider initial segmentation lexicon, 60.83 MB) reduced
missing multi-char word types from 14.75% to 11.71% and improved hard tune
split clause Top-1 by +0.8 / check split by +0.5 points, but failed the frozen
release gate: `articles_2026_12_21` Top-1 −0.63pp and `lccc_chat_test` Top-5
−0.60pp. It was rejected; `data/lite-ime-v6.lm` remains the shipped model.
The trainer keeps `-seg-top23` / `-seg-top4` flags for reproducing that
experiment.

### Second round experiments (not adopted)

Two further approaches were tested and rejected because they did not produce
a clear, safe gain:

- **Natural-clause listwise ranker**: 4,000 training clauses sampled from the
  training corpus produced 3,155 usable 16-candidate groups (base Top-1
  83.17%); fitting the 14 path features and applying the model to the hard
  tune/check splits moved Top-1 by only about +0.1pp (within noise). The
  existing ranker is not the bottleneck; the base trigram/lexicon score is.
- **Lexicon-boosted 250k-vocab model (`v7boost`)**: same segmentation as v6,
  62.04 MB, lexicon-only word prior boost 10× larger. Hard tune/check Top-1
  changed by only +0.09 / +0.08pp and dev splits stayed at v6 level; not
  shipped. The trainer keeps `-lex-boost`, `-seg-top23`, `-seg-top4` for
  reproducing the experiments.

The only kept change from this round is the slightly larger long-input full
candidate reserve (44 full + 1 prefix slot), which moved full-clause Top-45
from 82.74% to 82.99%, multi-clause from 73.95% to 74.08%, and word-chunk
Top-45 from 97.09% to 97.14% with no Top-1 change.

## Limited cross-commit context (user-approved, implemented)

The desktop IPC path now keeps at most the **last two model word IDs** of the
current continuous typing stream and uses them only as a bounded residual
rerank on the leading complete candidates:

- Weight 0.5, log10 delta cap 1.5, and a 0.5 log10 minimum gain before context
  can replace rank 1. Existing explicit user preferences are not overridden.
- It applies only when there is no partial selection inside the current preedit.
  The LM search itself and candidate pagination remain unchanged.
- Cleared on focus/blur, host/window switch, password fields, Enter, Esc,
  punctuation/raw idle keys, mode switch, mouse or select-op candidate click,
  idle caret jumps, Backspace/Delete/arrows outside composition, and after a
  10-second pause. Space/number commits in the same stream keep the context.
- Decode/UpdateWithPrefix remain context-free APIs; only
  Session.UpdateWithContext engages it (used by internal/ipc).

Measured effect on the frozen hard snapshot (same v6 model):

| Metric | Without context | With limited context | Delta |
|---|---:|---:|---:|
| Word chunks Top-1 | 77.01% | **77.68%** | +0.67pp |
| Word chunks Top-5 | 91.35% | **91.85%** | +0.50pp |
| Word chunks reconstructed exact | 57.52% | **58.44%** | +0.92pp |
| Word chunks reconstructed char acc | 88.20% | **88.81%** | +0.61pp |
| Word-chunk corrections / breaks | — | 49 / 7 | net +42 |
| Fixed-2 chunks Top-1 | 52.94% | **54.01%** | +1.07pp |
| Fixed-2 chunks Top-5 | 76.22% | **76.72%** | +0.50pp |
| Fixed-2 chunks reconstructed exact | 25.68% | **27.11%** | +1.43pp |
| Fixed-2 reconstructed char acc | 63.18% | **64.86%** | +1.68pp |
| Fixed-2 corrections / breaks | — | 132 / 17 | net +115 |

Regression tests added: TestLimitedContextDisambiguates,
TestContextRequiresMargin, TestLimitedContextAcrossSpaceCommit,
TestContextClearsAtBoundaries, TestMouseSelectionClearsContext,
TestContextRecordWindowAndExpiry. Existing blind-typing boundary tests such
as TestSpaceCommitStartsIndependentComposition and
TestCandidateOrderIndependentOfCommittedWords still pass.

## v8 model: appended place lexicon

A second model (`data/lite-ime-v8.lm`, 62.82 MB) keeps the exact v6 base
vocabulary/ngram tables and appends 60,000 Wanxiang administrative place names
from `diming.dict.yaml` as extra lexicon entries (with the v6 ranker retrained
with the same schema/exclusions and scale 0.625). The release gate passes with
the same dev/L2/L3 scores as v6 (Golden 103/103; holdout Top-1 unchanged,
zhihu Top-5 +0.07pp), and the hard-set results are:

| Metric | v6 | v8 |
|---|---:|---:|
| Place Top-1 | 32.78% | **49.83%** |
| Place Top-5 | 55.52% | **73.58%** |
| Place Top-45 | 74.92% | **89.63%** |
| Place pure-initials Top-45 | 10.03% | **47.83%** |
| Full-clause Top-1 / Top-5 / Top-45 | 66.74 / 78.34 / 82.99% | 66.74 / 78.38 / 83.03% |
| Multi-clause Top-1 / Top-5 / Top-45 | 58.81 / 69.64 / 74.08% | 58.87 / 69.64 / 74.14% |
| Word chunks with limited context Top-1 | 77.68% | 77.65% |
| Fixed-2 chunks with limited context Top-1 | 54.01% | 54.01% |

The slight context difference is within run-to-run candidate differences; the
20-word ranker/context design is unchanged. `data/lite-ime-v6.lm` and
`data/lite-ime-v5.lm` remain available for rollback.

## v9 model: appended shorthand dictionary metadata

`data/lite-ime-v9.lm` (62.95 MB) adds a compact abbreviation map to the v8
metadata trailer (8,108 codes, 11,074 in-vocabulary entries from Wanxiang
`abbrev.dict.yaml`), without touching base LM tables or vocabulary IDs. For
short non-full-pinyin letter queries the dictionary candidates are appended
after the existing top-5 candidates (so standard initials and learned
preferences do not lose their first page). It preserves standard shorthand
results and extends later pages:

| Metric | v8 | v9 |
|---|---:|---:|
| Hard shorthand entity Top-1 | 8.84% | **12.05%** |
| Hard shorthand entity Top-5 | 27.31% | **40.96%** |
| Hard shorthand entity Top-45 | 53.01% | **78.31%** |
| Standard short_words abbrev Top-1 / Top-5 | 55% / 95% | 55% / 95% |
| Full-clause Top-1 / Top-5 / Top-45 | 66.74 / 78.38 / 83.03% | 66.74 / 78.38 / 83.03% |
| Place Top-1 / Top-5 / Top-45 | 49.83 / 73.58 / 89.63% | 49.83 / 73.58 / 89.63% |
| Release gate (L1/L2/L3/L4) | PASS | PASS |

An earlier variant inserted dictionary entries directly after rank 1 and
improved hard shorthand Top-5 to 75.9%, but displaced standard-initial words
such as 广州/深圳 from short_words Top-5 (95%→85%), so it was rejected in favor
of preserving the existing top page.

## v10 model: complete shorthand tail candidates

`data/lite-ime-v10.lm` (63.44 MB) extends the v9 shorthand metadata with the
23,007 Wanxiang dictionary words that are not in the base vocab (stored as
text-only candidates after the top-5 reserve), so all 8,108 codes / ~34k
entries are available in later pages. Base LM/vocab/rank tables are unchanged.

| Metric | v9 | v10 |
|---|---:|---:|
| Hard shorthand entity Top-1 | 12.05% | 12.05% |
| Hard shorthand entity Top-5 | 40.96% | **43.37%** |
| Hard shorthand entity Top-45 | 78.31% | **89.96%** |
| Hard shorthand MRR | 0.29 | **0.31** |
| Standard short_words abbrev Top-1 / Top-5 | 55% / 95% | 55% / 95% |
| Full-clause / place / name / context metrics | unchanged | unchanged |
| Release gate | PASS | PASS |

Rejected name-prior experiment: surname/given-character counts from the
Chinese names corpus raised hard name Top-1 7.27%→15.0% and Top-5
22.73%→33.64%, but regressed normal phrase/chunk metrics (word chunks
77.01%→76.44%, fixed-2 52.93%→49.92%, place 49.83%→44.15%; full clause
66.74%→66.32%). It was reverted and is not in v10.

## Remaining exposed problems

1. **Overall natural-text Top-1 is still ~67%.** Domain save/recall gaps remain:
   Wiki 54.5%, medical 58.8%, news 58.5%. Some are real homophone ambiguities,
   some source typos/auto-label noise (see caveats); automatic labels make the
   exact proof noisy but the gap versus the 75–77% existing gate is large.
   Examples: `美国领导层如何解释对古巴的空袭` → `…空隙`; `只好使用降糖药物降糖`
   → `…讲堂`; `另一份正本…` → `另一份整本…`; `清方官员…屡起争执` →
   `请方官员…育婴房率其政治`.

2. **Long inputs still rank poorly.** Top-1 falls from 78% at 2–4 Hanzi to 47%
   at 15–24 and 20% at 25+; Top-45 for 25+ remains 22.9% because beyond the
   top ~8 beam paths the target is simply not reconstructed/ranked. Raising
   beam width to 384 only moved Top-1 by 0.00pp, so this is a model/scoring
   limit, not just beam capacity.

3. **Phrase-by-phrase and fixed 2-char commits accumulate errors.** Word-chunk
   per-chunk Top-1 is 77%, but fully exact reconstructed sentences are only
   ~57.5%; fixed 2-char chunks give 53% Top-1 and 25.6% exact sentences.
   Without cross-commit context (current design), short homophones such as
   `中药有问`/`中药又问`, `降糖`/`讲堂`, `眼睑下至`/`眼见夏至` cannot be resolved
   by later commits.

4. **Abbreviation / shorthand still not blind-typing reliable.** Pure initials
   on natural chunks: 15.9% Top-1 / 30.9% Top-5 (though Top-45 52.4%);
   shorthand-dictionary items: 8.8% Top-1 / 27.7% Top-5 / 52.6% Top-45.
   Mixed first-full initials are much better (33.7% / 54.1% / 68.5%), and
   2-char words reach 42.4% / 77.2% / 93.8%.

5. **Names and places rank poorly even when retrievable.** After the recall
   fix 60.5% of names and 74.3% of places appear in the 45-item list, but Top-1
   is only 7.3% / 32.8%; pure initials remain 0% (names) / 10% (places) Top-45.
   `wanxiang diming` and `abbrev` are present in `data/raw/wanxiang` but not
   used by the v5/v6 training. Examples: `林文照`→`林文昭`, `熊剑锋`→`熊建峰`,
   `香乐乡`→`想了想`, `漳县`→`彰显`, `nt`→`女童` rank 45, `uc`→`上次` absent.

6. **Typos are much better but not solved.** 3.9% of clean-Top-1 chunks are
   still broken by one swap, only 3/6289 clean-wrong chunks are rescued, and
   short single-char chunks (`de`→`ed`→English `Ed`, `ma`→`am`) or swaps
   creating another real syllable (`mingan`→`mingna`→`名那`) remain unfixed.
   Long inputs (>24 bytes) still get no correction at commit.

7. **v6's ranker did not transfer to natural text.** v6 vs v5 on the initial
   hard set was nearly identical on full clauses (66.78 vs 66.82), sentence
   groups (58.87 vs 58.87) and word chunks (77.03 vs 77.03); small gains only
   on shorthand/typo proxies. A natural-clause training/ranking approach is
   needed rather than extending the dictionary-derived word ranker.

## Caveats on labels / sources

- Pinyin labels are generated from `data/raw/pinyin.txt` + `large_pinyin.txt`
  using the same longest-match algorithm as the engine; rare/unlisted phrases
  with polyphonic characters may be mislabeled (e.g. colloquial `来咯` gets
  `lai ge` instead of `lai lo/le`).
- Some source texts are informal or contain author typos (`偶然见看到` for
  `偶然间看到`, `但贵` in an XHS post). These are real-world patterns but mean
  some "errors" are not engine mistakes.
- COIG-CQIA, ChineseNlpCorpus and news RSS terms/licenses need confirmation
  before redistribution (see `SOURCES.md`); this snapshot is local evaluation
  data only. These sets were not used for training or parameter fitting.
- Latencies are engine-only `Decode` timings on this Linux machine, after all
  training processes were idle.
