#!/usr/bin/env python3
"""Build the frozen hard/everyday evaluation snapshots under testdata/hard.

This script downloads a small, documented sample from public sources, extracts
Chinese clauses, aligns syllable labels with the same longest-match phrase
dictionary used by the engine, and writes TSV snapshots. The snapshots are then
used by cmd/hard-eval; evaluation never downloads data at runtime.

The snapshots are synthetic-label diagnostics built from public text. They are
not human keystroke logs and are not used for training or parameter fitting.
"""
from __future__ import annotations

import csv
import hashlib
import html
import io
import json
import random
import re
import sys
import time
import unicodedata
import urllib.parse
import urllib.request
import urllib.error
import xml.etree.ElementTree as ET
import zipfile
from collections import Counter, defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
RAW = ROOT / "data" / "raw"
OUT = ROOT / "testdata" / "hard"
UA = "lite-ime-hard-eval-builder/1.0 (offline IME evaluation research)"
SEED = 20261231
RNG = random.Random(SEED)

HANZI_RE = re.compile(r"[\u4e00-\u9fff]+")
NON_HANZI_RE = re.compile(r"[^\u4e00-\u9fff]+")
LATIN_DIGIT_RE = re.compile(r"[A-Za-z0-9]")
URL_RE = re.compile(r"https?://\S+")

# Same preferential readings as internal/pinyin.LoadCharPinyin.
COLLOQUIAL_FIRST = {
    "的": "de", "了": "le", "地": "de", "得": "de", "和": "he",
    "着": "zhe", "还": "hai", "都": "dou", "没": "mei", "什": "shen",
    "么": "me", "不": "bu", "一": "yi", "个": "ge", "这": "zhe",
    "那": "na", "哪": "na", "为": "wei", "只": "zhi", "要": "yao",
    "会": "hui", "说": "shuo", "过": "guo", "好": "hao", "看": "kan",
    "觉": "jue", "长": "chang", "重": "zhong", "行": "xing", "干": "gan",
    "发": "fa", "给": "gei", "把": "ba", "被": "bei", "让": "rang",
    "乐": "le", "数": "shu", "种": "zhong", "应": "ying", "当": "dang",
    "相": "xiang", "分": "fen", "正": "zheng", "难": "nan", "少": "shao",
    "便": "bian", "空": "kong", "间": "jian", "差": "cha", "更": "geng",
    "处": "chu", "教": "jiao", "调": "tiao", "解": "jie", "参": "can",
    "转": "zhuan", "量": "liang", "称": "cheng", "朝": "chao", "单": "dan",
    "降": "jiang", "落": "luo", "率": "lv", "省": "sheng", "露": "lu",
    "血": "xue", "熟": "shu", "喝": "he", "嗯": "en", "啊": "a",
    "呢": "ne", "吧": "ba", "吗": "ma", "哦": "o", "哈": "ha",
}


def log(*a):
    print(*a, file=sys.stderr, flush=True)


def norm_syllable(raw: str) -> str:
    raw = raw.strip().lower()
    out = []
    for ch in raw:
        if "a" <= ch <= "z":
            out.append(ch)
            continue
        d = unicodedata.normalize("NFD", ch)
        if not d:
            continue
        base, marks = d[0], d[1:]
        if base == "u" and "\u0308" in marks:
            out.append("v")
        elif base in "abcdefghijklmnopqrstuvwxyz":
            out.append(base)
    s = "".join(out)
    if s and s[0] in "jqxy":
        s = s.replace("v", "u")
    if s == "lue":
        s = "lve"
    if s == "nue":
        s = "nve"
    if s == "r":
        s = "er"
    return s


def load_char_dict(path: Path):
    out = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        if "#" in line:
            line = line.split("#", 1)[0].strip()
        parts = line.split(":", 1)
        if len(parts) != 2 or not parts[0].strip().startswith("U+"):
            continue
        try:
            r = chr(int(parts[0].strip()[2:], 16))
        except ValueError:
            continue
        seen, vals = set(), []
        for raw in parts[1].split(","):
            ns = norm_syllable(raw)
            if ns and ns not in seen and ns.isalpha():
                seen.add(ns)
                vals.append(ns)
        if vals:
            out[r] = vals
    for ch, pref in COLLOQUIAL_FIRST.items():
        vals = out.get(ch)
        if vals is None:
            continue
        if pref in vals:
            out[ch] = [pref] + [x for x in vals if x != pref]
    return out


def load_phrase_dict(path: Path):
    out = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.split(":", 1)
        if len(parts) != 2:
            continue
        word = parts[0].strip()
        fields = parts[1].split()
        if not word or len(fields) != len(word):
            continue
        syls = [norm_syllable(x) for x in fields]
        if all(s and s.isalpha() for s in syls):
            out[word] = syls
    return out


def word_to_syllables(word: str, chars, phrases):
    if word in phrases:
        return phrases[word]
    out = []
    i, n = 0, len(word)
    while i < n:
        matched = False
        for length in range(min(6, n - i), 1, -1):
            sub = word[i:i + length]
            if sub in phrases:
                out.extend(phrases[sub])
                i += length
                matched = True
                break
        if not matched:
            vals = chars.get(word[i])
            if not vals:
                return None
            out.append(vals[0])
            i += 1
    return out if len(out) == n else None


def jieba_words():
    freq = {}
    for line in (RAW / "jieba_dict.txt").read_text(encoding="utf-8", errors="ignore").splitlines():
        p = line.split()
        if len(p) >= 2 and p[0].isalpha():
            pass
        if len(p) >= 2:
            try:
                freq[p[0]] = float(p[1]) if p[1].replace(".", "", 1).isdigit() else 1.0
            except ValueError:
                freq[p[0]] = 1.0
    total = sum(freq.values()) or 1.0
    return freq, total


JIEBA_FREQ, JIEBA_TOTAL = None, 1.0


def segment_words(text: str):
    """Viterbi segmentation with jieba frequencies (single-char fallback)."""
    n = len(text)
    best = [(-1e30, 0)] * (n + 1)
    best[0] = (0.0, 0)
    for i in range(n):
        if best[i][0] < -1e20:
            continue
        for j in range(i + 1, min(n, i + 6) + 1):
            w = text[i:j]
            f = JIEBA_FREQ.get(w) if JIEBA_FREQ else None
            if f is None:
                if j != i + 1:
                    continue
                f = 1.0
            sc = best[i][0] + __import__("math").log(max(f, 1.0) / JIEBA_TOTAL)
            if sc > best[j][0]:
                best[j] = (sc, i)
    words = []
    i = n
    while i > 0:
        j = best[i][1]
        words.append(text[j:i])
        i = j
    words.reverse()
    return words


def chunk_lens(text: str):
    """Group dictionary words into short compositions of at most 4 Hanzi."""
    words = segment_words(text)
    chunks, cur = [], 0
    for w in words:
        for k in range(0, len(w), 4):
            part = w[k:k + 4]
            if cur + len(part) > 4 and cur > 0:
                chunks.append(cur)
                cur = 0
            cur += len(part)
    if cur:
        chunks.append(cur)
    if sum(chunks) != len(text):
        raise RuntimeError(f"chunk mismatch {text} {chunks}")
    return chunks


def fetch(url: str, cache: Path, refresh=False) -> bytes:
    if cache.exists() and not refresh:
        return cache.read_bytes()
    cache.parent.mkdir(parents=True, exist_ok=True)
    last = None
    for attempt in range(5):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": UA})
            with urllib.request.urlopen(req, timeout=20) as resp:
                data = resp.read()
            cache.write_bytes(data)
            return data
        except urllib.error.HTTPError as e:
            last = e
            if e.code in (400, 401, 403, 404):
                break
            time.sleep(3.0 if e.code == 429 else 1.5 * (attempt + 1))
        except Exception as e:  # noqa: BLE001
            last = e
            time.sleep(1.5 * (attempt + 1))
    raise RuntimeError(f"fetch failed {url}: {last}")


def strip_markup(s: str) -> str:
    s = html.unescape(s or "")
    s = re.sub(r"(?s)<script.*?</script>", " ", s)
    s = re.sub(r"(?s)<style.*?</style>", " ", s)
    s = re.sub(r"(?s)<[^>]+>", " ", s)
    s = URL_RE.sub(" ", s)
    return s


SIMPLE_SENT_RE = re.compile(r"[^。！？!?；;\n]+[。！？!?；;]?")
CLAUSE_SEP = set("，,；;：:、\t ")
TERMINAL_SEP = set("。！？!?；;\n")


def extract_sentence(doc: str):
    """Yield (group_id, clause_text, mixed_flag) from one raw text paragraph/sentence."""
    raise NotImplementedError


class Builder:
    def __init__(self):
        assert (RAW / "pinyin.txt").exists(), "data/raw pinyin dictionaries are required"
        self.chars = load_char_dict(RAW / "pinyin.txt")
        self.phrases = load_phrase_dict(RAW / "large_pinyin.txt")
        self.t2s = load_t2s()
        self.rows = []
        self.seen = set()
        self.skipped = Counter()
        self.group_seq = 0
        self.clause_seq = 0

    def add_sentence(self, text: str, domain: str, source: str, cap_per_doc=99):
        """Split one terminal-delimited raw sentence into clauses and a sentence group."""
        text = strip_markup(text)
        text = "".join(self.t2s.get(ch, ch) for ch in text)
        text = re.sub(r"\s+", " ", text).strip()
        if not text:
            return 0
        mixed = bool(LATIN_DIGIT_RE.search(text))
        # Strip bracketed annotations and obvious markup/labels.
        text = re.sub(r"[#*_`>|]+", " ", text)
        # A sentence may have multiple terminal parts. Process each independently.
        parts = re.split(r"[。！？!?；;\n]+", text)
        added = 0
        for part in parts:
            part = part.strip(" \t\"'“”‘’")
            if not part:
                continue
            # Split into groups at Latin/digit or other hard separators; keep
            # comma-like pauses inside one sentence group since a user can type
            # across them without switching modes.
            group_clauses = []
            current = []
            buf = []
            def flush_clause():
                nonlocal buf
                s = "".join(buf)
                buf = []
                if s:
                    current.append(s)
            def flush_group():
                nonlocal current, group_clauses
                flush_clause()
                if current:
                    group_clauses.append(current)
                current = []
            # Walk runes: CJK goes into buf; punctuation closes a clause;
            # Latin/digits/hard punctuation close the current group.
            for ch in part:
                o = ord(ch)
                if 0x4E00 <= o <= 0x9FFF:
                    buf.append(ch)
                elif ch in "，,、：:" or ch == " ":
                    if buf:
                        flush_clause()
                else:
                    if buf or current:
                        flush_group()
                    elif ch in "（()【】[]《》〈〉「」『』“”‘’\"'—-…·":
                        continue
                    else:
                        flush_group()
            flush_group()
            for clauses_in_group in group_clauses:
                clauses = []
                for c in clauses_in_group:
                    if 2 <= len(c) <= 45 and c not in self.seen:
                        clauses.append(c)
                    elif len(c) > 45:
                        # Long clause: split at ~20-char boundaries for evaluation.
                        for k in range(0, len(c), 20):
                            piece = c[k:k + 20]
                            if 2 <= len(piece) <= 45 and piece not in self.seen:
                                clauses.append(piece)
                if not clauses:
                    continue
                # All clauses share one group for long-sentence joining.
                self.group_seq += 1
                gid = f"g{self.group_seq:06d}"
                for c in clauses:
                    syls = word_to_syllables(c, self.chars, self.phrases)
                    if not syls:
                        self.skipped["missing_pinyin"] += 1
                        continue
                    self.seen.add(c)
                    self.clause_seq += 1
                    self.rows.append({
                        "group": gid,
                        "id": f"c{self.clause_seq:06d}",
                        "domain": domain,
                        "source": source,
                        "context": "mixed" if mixed else "pure",
                        "text": c,
                        "syllables": " ".join(syls),
                        "chunk_lens": ",".join(map(str, chunk_lens(c))),
                    })
                    added += 1
                    if added >= cap_per_doc:
                        return added
        return added

    def add_document(self, text: str, domain: str, source: str, cap=99):
        added = 0
        for line in strip_markup(text).splitlines():
            line = line.strip()
            if not line or line.startswith(("!", ">", "|", "```", "~~~")):
                continue
            if re.match(r"^#{1,6}\s", line):
                continue
            line = re.sub(r"^\s*[-*+]\s+", "", line)
            line = re.sub(r"^\s*\d+[.)、]\s+", "", line)
            for m in SIMPLE_SENT_RE.finditer(line):
                s = m.group(0).strip()
                if s and added < cap:
                    added += self.add_sentence(s, domain, source, cap - added)
        return added


def load_t2s():
    m = {}
    for line in (RAW / "TSCharacters.txt").read_text(encoding="utf-8").splitlines():
        if not line or line.startswith("#") or "\t" not in line:
            continue
        k, v = line.split("\t", 1)
        k = k.strip()
        vals = v.strip().split()
        if len(k) == 1 and vals:
            m[k] = vals[0][0]
    return m

def fetch_wikipedia(b: Builder):
    t2s = load_t2s()
    def conv(s):
        return "".join(t2s.get(ch, ch) for ch in s)
    titles_seen = set()
    added = 0
    # Four spaced slices of the 1.38M-article Chinese Wikipedia snapshot
    # (HF datasets-server rows API; avoids per-article wiki API rate limits).
    for off in [1000, 5000, 15000, 30000, 60000]:
        if added >= 480:
            break
        u = ("https://datasets-server.huggingface.co/rows?dataset=wikimedia%2Fwikipedia"
             f"&config=20231101.zh&split=train&offset={off}&length=12")
        try:
            d = json.loads(fetch(u, Path(f"/tmp/lite-hard-cache/wiki_hf_{off}.json")))
        except Exception as e:  # noqa: BLE001
            log("wiki hf failed", off, e)
            continue
        for entry in d.get("rows", []):
            if added >= 480:
                break
            row = entry["row"]
            title = row.get("title", "")
            text = conv(row.get("text", ""))
            if not text or title in titles_seen:
                continue
            titles_seen.add(title)
            paras = [x.strip() for x in text.split("\n") if x.strip()]
            cand = []
            for para in paras:
                if len(para) < 20 or para.endswith("：") or para.endswith(":"):
                    continue
                if sum(1 for c in para if "\u4e00" <= c <= "\u9fff") < 10:
                    continue
                children = [s.strip() for s in re.split(r"(?<=[。！？!?])", para) if s.strip()]
                cand.extend(children)
            RNG.shuffle(cand)
            got = 0
            for s in cand:
                if got >= 5 or added >= 480:
                    break
                hz = len("".join(HANZI_RE.findall(s)))
                if hz < 8 or hz > 120 or len(s) > 200 or "（）" in s or "()" in s:
                    continue
                before = len(b.rows)
                b.add_sentence(s, "wiki", "wiki:hf_snapshot", cap_per_doc=5 - got)
                got += len(b.rows) - before
            added += got
    log("wiki clauses added", added, "articles", len(titles_seen))


def fetch_news(b: Builder):
    feeds = {
        "bbc": "https://feeds.bbci.co.uk/zhongwen/simp/rss.xml",
        "rfi": "https://www.rfi.fr/cn/rss",
        "voa": "https://www.voachinese.com/api/z-pqpiev-qpp",
        "nyt": "https://cn.nytimes.com/rss/",
        "ft": "https://www.ftchinese.com/rss/feed",
    }
    for key, url in feeds.items():
        try:
            raw = fetch(url, Path(f"/tmp/lite-hard-cache/feed_{key}.xml"))
            root = ET.fromstring(raw)
        except Exception as e:  # noqa: BLE001
            log("news feed failed", key, e)
            continue
        items = root.findall(".//item")
        count = 0
        for item in items:
            if count >= 45:
                break
            title = "".join(t.text or "" for t in [item.find("title")] if t is not None)
            desc = ""
            for tag in ["description", "{http://purl.org/rss/1.0/modules/content/}encoded",
                        "{http://purl.org/rss/1.0/modules/content/}image"]:
                el = item.find(tag)
                if el is not None and el.text:
                    desc += " " + el.text
            text = strip_markup(title + " " + desc)
            text = html.unescape(text)
            for sent in re.split(r"[。！？!?]+", text):
                sent = sent.strip()
                if not sent:
                    continue
                # In RSS, descriptions often contain several sentences; take reasonable ones.
                if len(HANZI_RE.findall(sent) and "".join(HANZI_RE.findall(sent))) < 6:
                    continue
                if len(sent) > 220:
                    continue
                before = len(b.rows)
                b.add_sentence(sent, "news", "news:" + key, cap_per_doc=4)
                count += len(b.rows) - before
                if count >= 45:
                    break
        log("news", key, "items", len(items), "clauses", count)


def fetch_coig(b: Builder, cfg: str, domain: str, target: int):
    # The datasets-server rows endpoint serves at most 100 rows per request.
    offsets = [37, 613, 1499, 2603, 3701]
    added = 0
    for off in offsets:
        if added >= target:
            break
        url = ("https://datasets-server.huggingface.co/rows?dataset=m-a-p%2FCOIG-CQIA"
               f"&config={cfg}&split=train&offset={off}&length=60")
        try:
            raw = fetch(url, Path(f"/tmp/lite-hard-cache/coig_{cfg}_{off}.json"))
            d = json.loads(raw)
        except Exception as e:  # noqa: BLE001
            log("coig failed", cfg, off, e)
            continue
        for row in d.get("rows", []):
            if added >= target:
                break
            r = row["row"]
            src = "coig:" + cfg
            ins = str(r.get("instruction", ""))
            inp = str(r.get("input", ""))
            out = str(r.get("output", ""))
            if cfg == "xhs":
                use = [out]
            elif cfg == "finance":
                txt = inp
                if txt.startswith("text:<") and txt.endswith(">"):
                    txt = txt[6:-1]
                use = [txt]
            elif cfg == "ruozhiba":
                use = [ins]
            else:
                use = [ins, out]
            wrapper = re.compile(r"^\s*(请根据|请从|请将|请把|请用|请以|写一篇|写一个|生成一个|生成一篇|帮我写|给我写|按照以下|根据以下|将以下|把下面)")
            for txt in use:
                txt = "\n".join(line for line in txt.splitlines() if not wrapper.match(line))
                before = len(b.rows)
                b.add_document(txt, domain, src, cap=2)
                added += len(b.rows) - before
                if added >= target:
                    break
    log("coig", cfg, "added", added)


def fetch_waimai(b: Builder, target=160):
    raw = fetch("https://raw.githubusercontent.com/SophonPlus/ChineseNlpCorpus/master/datasets/waimai_10k/waimai_10k.csv",
                Path("/tmp/lite-hard-cache/waimai_10k.csv")).decode("utf-8", errors="ignore")
    reader = csv.reader(io.StringIO(raw))
    next(reader, None)
    rows = [r[1] for r in reader if len(r) >= 2 and r[1].strip()]
    RNG.shuffle(rows)
    added = 0
    for txt in rows:
        if added >= target:
            break
        before = len(b.rows)
        txt = re.sub(r"[^\u4e00-\u9fffA-Za-z0-9，。！？!?,.、；;：:\s]", " ", txt)
        b.add_sentence(txt, "social", "social:waimai", cap_per_doc=2)
        added += len(b.rows) - before
    log("waimai added", added)


def fetch_shopping(b: Builder, target=160):
    raw = fetch("https://raw.githubusercontent.com/SophonPlus/ChineseNlpCorpus/master/datasets/online_shopping_10_cats/online_shopping_10_cats.zip",
                Path("/tmp/lite-hard-cache/online_shopping_10_cats.zip"))
    z = zipfile.ZipFile(io.BytesIO(raw))
    reader = csv.reader(io.StringIO(z.read("online_shopping_10_cats.csv").decode("utf-8", errors="ignore")))
    header = next(reader, None)
    rows = []
    for r in reader:
        if len(r) >= 3:
            rows.append((r[0], r[2]))
    RNG.shuffle(rows)
    added = 0
    for cat, txt in rows:
        if added >= target:
            break
        before = len(b.rows)
        b.add_sentence(txt, "social", "social:shopping", cap_per_doc=2)
        added += len(b.rows) - before
    log("shopping added", added)


def fetch_names_and_brands(b: Builder):
    names_url = ("https://raw.githubusercontent.com/wainshine/Chinese-Names-Corpus/master/"
                 "Chinese_Names_Corpus/Chinese_Names_Corpus%EF%BC%88120W%EF%BC%89.txt")
    raw = fetch(names_url, Path("/tmp/lite-hard-cache/chinese_names_120w.txt")).decode("utf-8", errors="ignore")
    names = []
    for line in raw.splitlines():
        s = line.strip()
        if 2 <= len(s) <= 3 and all("\u4e00" <= ch <= "\u9fff" for ch in s):
            names.append(s)
    RNG.shuffle(names)
    added = 0
    for name in names:
        if added >= 220:
            break
        syls = word_to_syllables(name, b.chars, b.phrases)
        if not syls:
            continue
        # Keep only names whose every character has a single reading in the local dictionary,
        # so the gold pronunciation is unambiguous.
        if any(len(b.chars.get(ch, [])) != 1 for ch in name):
            continue
        b.entities.append({
            "kind": "name", "text": name, "input": "".join(syls),
            "source": "names_corpus:apache2", "syllables": " ".join(syls),
        })
        added += 1
    log("names added", added)


def fetch_places(b: Builder, path=RAW / "wanxiang" / "diming.dict.yaml"):
    entries = []
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line or line[0] in "#\t ":
            continue
        p = line.split("\t")
        if len(p) < 3:
            continue
        word, py, wt = p[0].strip(), p[1].strip(), p[2].strip()
        if not (2 <= len(word) <= 4) or not all("\u4e00" <= ch <= "\u9fff" for ch in word):
            continue
        fields = py.split()
        if len(fields) != len(word):
            continue
        syls = [norm_syllable(x) for x in fields]
        if not all(s and s.isalpha() for s in syls):
            continue
        try:
            weight = float(wt)
        except ValueError:
            continue
        entries.append((word, syls, weight))
    rng = random.Random(SEED + 3)
    by_weight = sorted(entries, key=lambda x: -x[2])
    chosen = by_weight[:120] + rng.sample(entries, min(180, len(entries)))
    seen = set()
    for word, syls, _ in chosen:
        if (word, tuple(syls)) in seen:
            continue
        seen.add((word, tuple(syls)))
        b.entities.append({
            "kind": "place", "text": word, "input": "".join(syls),
            "source": "wanxiang:diming:ccby4", "syllables": " ".join(syls),
        })
    log("places added", len(b.entities))


def fetch_abbrev(b: Builder, path=RAW / "wanxiang" / "abbrev.dict.yaml"):
    entries = []
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line or line[0] in "#\t ":
            continue
        p = line.split("\t")
        if len(p) < 2:
            continue
        word, code = p[0].strip(), p[1].strip().lower()
        if not (2 <= len(word) <= 4) or not all("\u4e00" <= ch <= "\u9fff" for ch in word):
            continue
        if not code.isalpha() or not (2 <= len(code) <= 4) or len(code) != len(word):
            continue
        if code[0] not in "abcdefghijklmnopqrstuvwxyz":
            continue
        entries.append((word, code))
    rng = random.Random(SEED + 5)
    pool2 = [x for x in entries[:3500] if len(x[0]) == 2 and len(x[1]) == 2]
    pool34 = [x for x in entries[:5000] if 3 <= len(x[0]) <= 4 and len(x[1]) == len(x[0])]
    rng.shuffle(pool2)
    rng.shuffle(pool34)
    chosen = pool2[:150] + pool34[:100]
    seen, added = set(), 0
    for word, code in chosen:
        if word in seen or added >= 250:
            continue
        seen.add(word)
        syls = word_to_syllables(word, b.chars, b.phrases)
        if not syls:
            continue
        b.entities.append({
            "kind": "abbrev", "text": word, "input": code,
            "source": "wanxiang:abbrev:ccby4", "syllables": " ".join(syls),
        })
        added += 1
    log("abbrev added", added)


def fetch_medical(b: Builder, target=320):
    raw = fetch("https://raw.githubusercontent.com/Toyhom/Chinese-medical-dialogue-data/master/Data_%E6%95%B0%E6%8D%AE/IM_%E5%86%85%E7%A7%91/%E5%86%85%E7%A7%91.txt",
                Path("/tmp/lite-hard-cache/medical_neike.txt")).decode("gb18030", errors="ignore")
    lines = [x.strip() for x in raw.splitlines() if x.strip()]
    added = 0
    # Alternate question/answer lines; sample deterministically from both.
    pairs = []
    for i in range(0, len(lines) - 1, 2):
        q, ans = lines[i], lines[i + 1]
        if "," in q:
            title, ask = q.split(",", 1)
            pairs.append((title + "。" + ask, ans))
        else:
            pairs.append((q, ans))
    RNG.shuffle(pairs)
    for q, ans in pairs:
        if added >= target:
            break
        for text, cap in ((q, 2), (ans, 2)):
            if added >= target:
                break
            before = len(b.rows)
            b.add_sentence(text, "medical", "medical:neike", cap_per_doc=cap)
            added += len(b.rows) - before
    log("medical added", added)


def fetch_tech(b: Builder, target=580):
    urls = [
        "https://raw.githubusercontent.com/deepseek-ai/DeepSeek-R1/main/README.md",
        "https://raw.githubusercontent.com/QwenLM/Qwen3/main/README.md",
        "https://raw.githubusercontent.com/QwenLM/Qwen2.5/main/README.md",
        "https://raw.githubusercontent.com/vuejs-translations/docs-zh-cn/main/src/guide/introduction.md",
        "https://raw.githubusercontent.com/vuejs-translations/docs-zh-cn/main/src/guide/essentials/computed.md",
        "https://raw.githubusercontent.com/vuejs-translations/docs-zh-cn/main/src/guide/essentials/reactivity-fundamentals.md",
        "https://raw.githubusercontent.com/vuejs-translations/docs-zh-cn/main/src/guide/essentials/watchers.md",
        "https://raw.githubusercontent.com/lobehub/lobe-chat/main/README.zh-CN.md",
        "https://raw.githubusercontent.com/dcloudio/uni-app/master/README.md",
        "https://raw.githubusercontent.com/langgenius/dify/main/README.md",
        "https://raw.githubusercontent.com/macrozheng/mall/master/README.md",
        "https://raw.githubusercontent.com/baidu/amis/master/README.md",
        "https://raw.githubusercontent.com/dromara/hutool/master/README.md",
        "https://raw.githubusercontent.com/Snailclimb/JavaGuide/main/README.md",
        "https://raw.githubusercontent.com/ruanyf/weekly/master/README.md",
        "https://raw.githubusercontent.com/PaddlePaddle/Paddle/develop/README_cn.md",
        "https://raw.githubusercontent.com/InternLM/InternLM/main/README_zh-CN.md",
        "https://raw.githubusercontent.com/huggingface/transformers/main/README_zh-hans.md",
        "https://raw.githubusercontent.com/golang/go/master/doc/go1.22.html",
        "https://raw.githubusercontent.com/traefik/traefik/master/docs/content/zh-cn/README.md",
        "https://raw.githubusercontent.com/minio/minio/master/README.md",
        "https://raw.githubusercontent.com/etcd-io/etcd/main/README.md",
        "https://raw.githubusercontent.com/grpc/grpc-go/master/README.md",
        "https://raw.githubusercontent.com/gin-gonic/gin/master/README.md",
        "https://raw.githubusercontent.com/gofiber/fiber/master/README.md",
        "https://raw.githubusercontent.com/redis/go-redis/master/README.md",
        "https://raw.githubusercontent.com/go-gorm/gorm/master/README.md",
        "https://raw.githubusercontent.com/spf13/cobra/main/README.md",
        "https://raw.githubusercontent.com/uber-go/zap/master/README.md",
        "https://raw.githubusercontent.com/astaxie/build-web-application-with-golang/master/README.md",
    ]
    added = 0
    for i, url in enumerate(urls):
        if added >= 360:
            break
        try:
            raw = fetch(url, Path(f"/tmp/lite-hard-cache/readme_{i}.md")).decode("utf-8", errors="ignore")
        except Exception as e:  # noqa: BLE001
            log("readme failed", url, e)
            continue
        # If the README is predominantly English (no Chinese), skip quickly.
        if len(HANZI_RE.findall(raw)) < 60:
            continue
        before = len(b.rows)
        b.add_document(raw, "tech", "tech:readme", cap=22)
        got = len(b.rows) - before
        added += got
        log("readme", url.split("githubusercontent.com/")[-1], "n", got)
    # Real user issues (search API is rate-limited; fetch only five repos).
    issue_queries = [
        "repo:vuejs/core is:issue",
        "repo:lobehub/lobe-chat is:issue",
        "repo:langgenius/dify is:issue",
        "repo:dcloudio/uni-app is:issue",
        "repo:baidu/amis is:issue",
    ]
    for i, q in enumerate(issue_queries):
        if added >= target:
            break
        u = ("https://api.github.com/search/issues?q=" + urllib.parse.quote(q) +
             "&per_page=30&sort=created&order=desc")
        try:
            raw = fetch(u, Path(f"/tmp/lite-hard-cache/issues_{i}.json"))
            d = json.loads(raw)
        except Exception as e:  # noqa: BLE001
            log("issues failed", q, e)
            continue
        for item in d.get("items", []):
            if added >= target:
                break
            body = (item.get("title") or "") + "\n" + (item.get("body") or "")
            if len(HANZI_RE.findall(body) and "".join(HANZI_RE.findall(body))) < 20:
                continue
            before = len(b.rows)
            b.add_document(body, "tech", "tech:issue", cap=3)
            added += len(b.rows) - before
        time.sleep(1)
        log("issues", q, "added total", added)
    log("tech added", added)


def write_outputs(b: Builder):
    OUT.mkdir(parents=True, exist_ok=True)
    # Drop groups/clauses that ended up without a meaningful sentence context? keep all.
    rows = sorted(b.rows, key=lambda r: (r["domain"], r["source"], r["id"]))
    with (OUT / "clauses.tsv").open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f, delimiter="\t", lineterminator="\n")
        w.writerow(["id", "group", "domain", "source", "context", "text", "syllables", "chunk_lens"])
        for r in rows:
            w.writerow([r[k] for k in ["id", "group", "domain", "source", "context", "text", "syllables", "chunk_lens"]])
    with (OUT / "entities.tsv").open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f, delimiter="\t", lineterminator="\n")
        w.writerow(["kind", "text", "input", "source", "syllables"])
        seen = set()
        for r in b.entities:
            key = (r["kind"], r["text"], r["input"])
            if key in seen:
                continue
            seen.add(key)
            w.writerow([r[k] for k in ["kind", "text", "input", "source", "syllables"]])
    counts = Counter((r["domain"], r["source"]) for r in rows)
    groups = len({r["group"] for r in rows})
    log("wrote clauses", len(rows), "groups", groups, "entities", len(b.entities), "skipped", dict(b.skipped))
    for k in sorted(counts):
        log(" ", k, counts[k])
    lens = sorted(len(r["text"]) for r in rows)
    log("text len min/med/p95/max", lens[0], lens[len(lens) // 2], lens[int(len(lens) * 0.95)], lens[-1])


def main():
    global RNG, JIEBA_FREQ, JIEBA_TOTAL
    refresh = "--refresh" in sys.argv
    JIEBA_FREQ, JIEBA_TOTAL = jieba_words()
    if refresh:
        for p in Path("/tmp/lite-hard-cache").glob("*"):
            if p.is_file():
                p.unlink()
    RNG = random.Random(SEED)
    b = Builder()
    b.entities = []
    fetch_wikipedia(b)
    fetch_news(b)
    fetch_coig(b, "segmentfault", "tech", 220)
    fetch_coig(b, "xhs", "social", 180)
    fetch_coig(b, "douban", "social", 160)
    fetch_coig(b, "ruozhiba", "social", 60)
    fetch_coig(b, "finance", "news", 80)
    fetch_coig(b, "wiki", "wiki", 80)
    fetch_waimai(b)
    fetch_shopping(b)
    fetch_tech(b)
    fetch_medical(b)
    fetch_names_and_brands(b)
    fetch_places(b)
    fetch_abbrev(b)
    write_outputs(b)


if __name__ == "__main__":
    main()
