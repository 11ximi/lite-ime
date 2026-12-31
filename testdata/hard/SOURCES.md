# Hard / everyday evaluation snapshot

Snapshot date: 2026-12-31. Built by `scripts/build_hard_eval.py` with cache under
`/tmp/lite-hard-cache`; the generated TSV files are frozen so evaluation does
not depend on live network or on `data/raw` pinyin dictionaries at runtime.

**This is a diagnostic set, not ground-truth user logs.** Chinese clauses are
real public text; pinyin labels are generated automatically from the same
`data/raw/pinyin.txt` + `data/raw/large_pinyin.txt` dictionaries used by the
engine (longest-phrase-match, then character reading, with the same colloquial
reading priorities). Unlisted phrases containing polyphonic characters can
therefore be mislabelled, and source text may contain genuine informal typos
or ungrammatical fragments. These limitations are part of why the set measures
hard natural input; individual failures should be spot-checked before treating
them as engine bugs. Do not train on these snapshots or tune parameters on them.

## Files

- `clauses.tsv` — 2,387 Chinese clauses in 1,780 groups from 16 source buckets.
  Columns: `id`, `group` (contiguous clauses joinable into one multi-clause
  sentence), `domain`, `source`, `context` (`pure` or `mixed` original context),
  `text` (simplified Hanzi), `syllables` (space-separated per character),
  `chunk_lens` (word-based chunks from jieba Viterbi segmentation, merged up to
  4 Hanzi).
- `entities.tsv` — 768 standalone items: 299 place names from Wanxiang
  `diming`, 220 given/full names, 249 shorthand-code words.
  Columns: `kind`, `text`, `input` (full pinyin or shorthand code), `source`,
  `syllables`.

Domain counts: social 723, tech 699, wiki 380, medical 320, news 265.

## Sources

| source tag | content / URL | notes and license |
|---|---|---|
| `wiki:hf_snapshot` (300 clauses) | Chinese Wikipedia snapshot `wikimedia/wikipedia` config `20231101.zh` via HuggingFace datasets-server rows API at offsets 1000/5000/15000/30000/60000, traditional→simplified with `data/raw/TSCharacters.txt` (OpenCC, Apache-2.0) | Wikipedia text CC BY-SA 4.0; 60 sampled articles, sentences mixed across topics |
| `coig:segmentfault` (220), `coig:xhs` (180), `coig:douban` (161), `coig:wiki` (80), `coig:finance` (80), `coig:ruozhiba` (60) | `m-a-p/COIG-CQIA` via HF datasets-server rows API (`config=train`, offsets 37/613/1499/2603/3701), selected fields: questions/posts/answers, wrapper prompts filtered | HF card currently says license “More Information Needed”; no GitHub license detected. Treat as local research excerpts; confirm terms before redistributing. Fields are curated/instruction-style, not raw user logs |
| `news:bbc` (46), `news:rfi` (45), `news:nyt` (46), `news:ft` (48) | Current BBC Chinese, RFI Chinese, NYT Chinese, FT Chinese RSS titles/descriptions fetched 2026-12-31 | Publisher copyright; short snippets for local evaluation only, not for redistribution |
| `social:waimai` (161) | `SophonPlus/ChineseNlpCorpus` `datasets/waimai_10k/waimai_10k.csv` (food-delivery reviews) | Upstream repo declares no license in GitHub metadata; short excerpts; verify before redistribution |
| `social:shopping` (161) | same repo `online_shopping_10_cats.zip` (e-commerce reviews across 10 categories) | same caveat |
| `tech:readme` (308) | Prose from raw README/docs of DeepSeek-R1, Qwen3/Qwen2.5, Vue zh-CN docs, LobeChat, uni-app, mall, amis, Hutool, JavaGuide, weekly, Paddle, InternLM (and lenient fallback for unavailable URLs) | Respective open-source project licenses; short excerpts |
| `tech:issue` (171) | GitHub issue titles/bodies (Chinese) from `vuejs/core`, `langgenius/dify`, `dcloudio/uni-app`, `baidu/amis` via GitHub Search API | Project licenses; user-generated issue text, contains templates/typos |
| `medical:neike` (320) | `Toyhom/Chinese-medical-dialogue-data` `Data_数据/IM_内科/内科.txt` (patient questions and doctor answers), GB18030 decoded | Repo MIT license (per GitHub) |
| `names_corpus:apache2` (220 entities) | `wainshine/Chinese-Names-Corpus` `Chinese_Names_Corpus（120W）.txt` | Apache-2.0; only names whose characters have one reading in the local char dictionary, so labels are unambiguous |
| `wanxiang:diming:ccby4` (299 entities) | `data/raw/wanxiang/diming.dict.yaml` administrative place names with supplied pinyin/weights | CC BY 4.0 (Wanxiang data); common top-weight plus random sample |
| `wanxiang:abbrev:ccby4` (249 entities) | `data/raw/wanxiang/abbrev.dict.yaml` shorthand words; 150 two-char and 100 three/four-char chosen from early/common portion | CC BY 4.0; dictionary is present in repo data but not used by the v5/v6 trainer |

All clause text is simplified Hanzi (OpenCC T2S applied to all sources). Each
clause was split at punctuation/Latin/digits; clauses shorter than 2 or longer
than 45 Hanzi were split/discarded; exact duplicate clauses were dropped
globally.

## Reproduce / evaluate

```bash
python3 scripts/build_hard_eval.py          # downloads and rewrites snapshots
go run ./cmd/hard-eval -model data/lite-ime-v6.lm -examples 5
go run ./cmd/hard-eval -model data/lite-ime-v5.lm -json /tmp/hard-v5.json
```

Note that `build_hard_eval.py` uses live sources whose contents may change;
the committed TSV snapshot is the fixed reference for comparisons.
