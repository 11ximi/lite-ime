package pinyin

import (
	"bufio"
	"os"
	"sort"
	"strconv"
	"strings"
)

// All canonical Mandarin Pinyin syllables (keyboard-normalized: lü/nü -> lv/nv, ju/qu/xu/yu -> u).
var canonicalSyllables = []string{
	"a", "ai", "an", "ang", "ao",
	"ba", "bai", "ban", "bang", "bao", "bei", "ben", "beng", "bi", "bian", "biao", "bie", "bin", "bing", "bo", "bu",
	"ca", "cai", "can", "cang", "cao", "ce", "cen", "ceng", "cha", "chai", "chan", "chang", "chao", "che", "chen", "cheng", "chi", "chong", "chou", "chu", "chua", "chuai", "chuan", "chuang", "chui", "chun", "chuo", "ci", "cong", "cou", "cu", "cuan", "cui", "cun", "cuo",
	"da", "dai", "dan", "dang", "dao", "de", "dei", "den", "deng", "di", "dia", "dian", "diao", "die", "ding", "diu", "dong", "dou", "du", "duan", "dui", "dun", "duo",
	"e", "ei", "en", "eng", "er",
	"fa", "fan", "fang", "fei", "fen", "feng", "fiao", "fo", "fou", "fu",
	"ga", "gai", "gan", "gang", "gao", "ge", "gei", "gen", "geng", "gong", "gou", "gu", "gua", "guai", "guan", "guang", "gui", "gun", "guo",
	"ha", "hai", "han", "hang", "hao", "he", "hei", "hen", "heng", "hm", "hng", "hong", "hou", "hu", "hua", "huai", "huan", "huang", "hui", "hun", "huo",
	"ji", "jia", "jian", "jiang", "jiao", "jie", "jin", "jing", "jiong", "jiu", "ju", "juan", "jue", "jun",
	"ka", "kai", "kan", "kang", "kao", "ke", "kei", "ken", "keng", "kong", "kou", "ku", "kua", "kuai", "kuan", "kuang", "kui", "kun", "kuo",
	"la", "lai", "lan", "lang", "lao", "le", "lei", "leng", "li", "lia", "lian", "liang", "liao", "lie", "lin", "ling", "liu", "lo", "long", "lou", "lu", "luan", "lun", "luo", "lv", "lve",
	"m", "ma", "mai", "man", "mang", "mao", "me", "mei", "men", "meng", "mi", "mian", "miao", "mie", "min", "ming", "miu", "mo", "mou", "mu",
	"n", "na", "nai", "nan", "nang", "nao", "ne", "nei", "nen", "neng", "ng", "ni", "nian", "niang", "niao", "nie", "nin", "ning", "niu", "nong", "nou", "nu", "nuan", "nun", "nuo", "nv", "nve",
	"o", "ou",
	"pa", "pai", "pan", "pang", "pao", "pei", "pen", "peng", "pi", "pian", "piao", "pie", "pin", "ping", "po", "pou", "pu",
	"qi", "qia", "qian", "qiang", "qiao", "qie", "qin", "qing", "qiong", "qiu", "qu", "quan", "que", "qun",
	"ran", "rang", "rao", "re", "ren", "reng", "ri", "rong", "rou", "ru", "rua", "ruan", "rui", "run", "ruo",
	"sa", "sai", "san", "sang", "sao", "se", "sen", "seng", "sha", "shai", "shan", "shang", "shao", "she", "shei", "shen", "sheng", "shi", "shou", "shu", "shua", "shuai", "shuan", "shuang", "shui", "shun", "shuo", "si", "song", "sou", "su", "suan", "sui", "sun", "suo",
	"ta", "tai", "tan", "tang", "tao", "te", "tei", "teng", "ti", "tian", "tiao", "tie", "ting", "tong", "tou", "tu", "tuan", "tui", "tun", "tuo",
	"wa", "wai", "wan", "wang", "wei", "wen", "weng", "wo", "wu",
	"xi", "xia", "xian", "xiang", "xiao", "xie", "xin", "xing", "xiong", "xiu", "xu", "xuan", "xue", "xun",
	"ya", "yan", "yang", "yao", "ye", "yi", "yin", "ying", "yo", "yong", "you", "yu", "yuan", "yue", "yun",
	"za", "zai", "zan", "zang", "zao", "ze", "zei", "zen", "zeng", "zha", "zhai", "zhan", "zhang", "zhao", "zhe", "zhei", "zhen", "zheng", "zhi", "zhong", "zhou", "zhu", "zhua", "zhuai", "zhuan", "zhuang", "zhui", "zhun", "zhuo", "zi", "zong", "zou", "zu", "zuan", "zui", "zun", "zuo",
}

var (
	syllableSet      map[string]bool
	fullSyllableSet  map[string]bool
	syllablePrefixes map[string][]string // prefix -> list of matching canonical full syllables (for incomplete input)
	maxSyllableLen   int
	toneReplaceTable map[rune]rune
)

// isRareInterjectionSyllable reports consonant-only interjection readings ("m", "n", "ng", "hm", "hng")
// present in Unicode pinyin tables (呒/呣/嗯/噷/哼). Keeping them in syllableSet preserves training
// compatibility, while excluding them from fullSyllableSet prevents them from hijacking consonant-initial
// abbreviations (e.g. "gongn" -> 功能 instead of 共嗯, "shenm" -> 什么 instead of 神呒, "nhao" -> 你好).
func isRareInterjectionSyllable(s string) bool {
	return s == "n" || s == "m" || s == "ng" || s == "hm" || s == "hng"
}

// missingGCorrections maps unambiguous non-syllable -n prefixes to their unique -ng canonical syllable.
// This covers the most common Mandarin fast-typing omission/fuzzy pattern (e.g. "gonn" -> "gong'n" 功能,
// "gonneng" -> 功能, "zhonw" -> 中文, "zhonguo" -> 中国, "donx" -> 东西, "dinw" -> 定位, "tenx" -> 腾讯).
var missingGCorrections = map[string]string{
	// All 17 Mandarin -ong syllables (-on is never a valid syllable)
	"con": "cong", "don": "dong", "gon": "gong", "hon": "hong",
	"kon": "kong", "lon": "long", "non": "nong", "ron": "rong",
	"son": "song", "ton": "tong", "yon": "yong", "zon": "zong",
	"chon": "chong", "jion": "jiong", "qion": "qiong", "xion": "xiong", "zhon": "zhong",
	// Non-syllable -in/-en -> -ing/-eng (guarded against vowel-following splits like di+na / ti+neng)
	"din": "ding", "tin": "ting", "len": "leng", "ten": "teng",
}

func isASCIIVowelByte(c byte) bool {
	return c == 'a' || c == 'e' || c == 'i' || c == 'o' || c == 'u' || c == 'v'
}

func init() {
	syllableSet = make(map[string]bool, len(canonicalSyllables))
	fullSyllableSet = make(map[string]bool, len(canonicalSyllables))
	syllablePrefixes = make(map[string][]string, 1024)
	for _, s := range canonicalSyllables {
		syllableSet[s] = true
		if len(s) > maxSyllableLen {
			maxSyllableLen = len(s)
		}
		if isRareInterjectionSyllable(s) {
			continue
		}
		fullSyllableSet[s] = true
		for l := 1; l <= len(s); l++ {
			p := s[:l]
			syllablePrefixes[p] = append(syllablePrefixes[p], s)
		}
	}
	toneReplaceTable = map[rune]rune{
		'ā': 'a', 'á': 'a', 'ǎ': 'a', 'à': 'a',
		'ē': 'e', 'é': 'e', 'ě': 'e', 'è': 'e', 'ê': 'e', 'ế': 'e', 'ề': 'e',
		'ī': 'i', 'í': 'i', 'ǐ': 'i', 'ì': 'i',
		'ō': 'o', 'ó': 'o', 'ǒ': 'o', 'ò': 'o',
		'ū': 'u', 'ú': 'u', 'ǔ': 'u', 'ù': 'u',
		'ǖ': 'v', 'ǘ': 'v', 'ǚ': 'v', 'ǜ': 'v', 'ü': 'v',
		'ń': 'n', 'ň': 'n', 'ǹ': 'n',
		'ḿ': 'm', 'm': 'm',
	}
}

// IsValidSyllable reports whether s is a canonical keyboard-normalized Mandarin syllable.
func IsValidSyllable(s string) bool {
	return syllableSet[s]
}

// IsFullSyllable reports whether s is a regular Mandarin syllable used in normal segmentation
// (excluding rare consonant-only interjections like "m", "n", "ng", "hm", "hng").
func IsFullSyllable(s string) bool {
	return fullSyllableSet[s]
}

// PrefixMatches returns canonical syllables that start with prefix.
func PrefixMatches(prefix string) []string {
	return syllablePrefixes[prefix]
}

// MaxSyllableLen returns the maximum byte length of any canonical syllable.
func MaxSyllableLen() int {
	return maxSyllableLen
}

// CanonicalSyllables returns all canonical Mandarin syllables (including rare interjections).
func CanonicalSyllables() []string {
	out := make([]string, len(canonicalSyllables))
	copy(out, canonicalSyllables)
	return out
}

// NormalizeSyllable converts a tone-marked or Unicode pinyin syllable to keyboard ASCII (e.g. "lǜ" -> "lv", "qù" -> "qu").
func NormalizeSyllable(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if rep, ok := toneReplaceTable[r]; ok {
			b.WriteRune(rep)
		} else if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if s == "" {
		return ""
	}
	// j/q/x/y + ü is always typed with 'u' on standard keyboards
	if (s[0] == 'j' || s[0] == 'q' || s[0] == 'x' || s[0] == 'y') && strings.ContainsRune(s, 'v') {
		s = strings.ReplaceAll(s, "v", "u")
	}
	// Common historical variants in pinyin-data
	switch s {
	case "lue":
		s = "lve"
	case "nue":
		s = "nve"
	case "r":
		s = "er"
	}
	return s
}

// InitialOf returns the single-letter initial used for abbreviation matching.
func InitialOf(syl string) byte {
	if len(syl) == 0 {
		return 0
	}
	return syl[0]
}

// InitialKey converts a syllable slice into an abbreviation key like "j't't'q".
func InitialKey(syls []string) string {
	if len(syls) == 0 {
		return ""
	}
	buf := make([]byte, 0, len(syls)*2-1)
	for i, s := range syls {
		if i > 0 {
			buf = append(buf, '\'')
		}
		if len(s) > 0 {
			buf = append(buf, s[0])
		}
	}
	return string(buf)
}

// LoadCharPinyin loads mozillazg/pinyin-data pinyin.txt into rune -> deduplicated ordered syllables.
func LoadCharPinyin(path string) (map[rune][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	res := make(map[rune][]string, 45000)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		codeStr := strings.TrimSpace(parts[0])
		if !strings.HasPrefix(codeStr, "U+") {
			continue
		}
		cp, err := strconv.ParseInt(codeStr[2:], 16, 32)
		if err != nil {
			continue
		}
		r := rune(cp)
		rawSyls := strings.Split(parts[1], ",")
		seen := make(map[string]bool, len(rawSyls))
		var out []string
		for _, rs := range rawSyls {
			ns := NormalizeSyllable(rs)
			if ns != "" && IsValidSyllable(ns) && !seen[ns] {
				seen[ns] = true
				out = append(out, ns)
			}
		}
		if len(out) > 0 {
			res[r] = out
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}

	// Ensure most frequent colloquial reading comes first for critical polyphone function characters.
	colloquialFirst := map[rune]string{
		'的': "de", '了': "le", '地': "de", '得': "de", '和': "he",
		'着': "zhe", '还': "hai", '都': "dou", '没': "mei", '什': "shen",
		'么': "me", '不': "bu", '一': "yi", '个': "ge", '这': "zhe",
		'那': "na", '哪': "na", '为': "wei", '只': "zhi", '要': "yao",
		'会': "hui", '说': "shuo", '过': "guo", '好': "hao", '看': "kan",
		'觉': "jue", '长': "chang", '重': "zhong", '行': "xing", '干': "gan",
		'发': "fa", '给': "gei", '把': "ba", '被': "bei", '让': "rang",
		'乐': "le", '数': "shu", '种': "zhong", '应': "ying", '当': "dang",
		'相': "xiang", '分': "fen", '正': "zheng", '难': "nan", '少': "shao",
		'便': "bian", '空': "kong", '间': "jian", '差': "cha", '更': "geng",
		'处': "chu", '教': "jiao", '调': "tiao", '解': "jie", '参': "can",
		'转': "zhuan", '量': "liang", '称': "cheng", '朝': "chao", '单': "dan",
		'降': "jiang", '落': "luo", '率': "lv", '省': "sheng", '露': "lu",
		'血': "xue", '熟': "shu", '喝': "he", '嗯': "en", '啊': "a",
		'呢': "ne", '吧': "ba", '吗': "ma", '哦': "o", '哈': "ha",
	}
	for r, pref := range colloquialFirst {
		if list, ok := res[r]; ok {
			res[r] = moveToFront(list, pref)
		}
	}
	return res, nil
}

func moveToFront(list []string, target string) []string {
	idx := -1
	for i, s := range list {
		if s == target {
			idx = i
			break
		}
	}
	if idx <= 0 {
		if idx == -1 && IsValidSyllable(target) {
			return append([]string{target}, list...)
		}
		return list
	}
	out := make([]string, len(list))
	out[0] = target
	copy(out[1:idx+1], list[:idx])
	copy(out[idx+1:], list[idx+1:])
	return out
}

// LoadPhrasePinyin loads mozillazg/phrase-pinyin-data large_pinyin.txt into word -> syllable slice.
func LoadPhrasePinyin(path string) (map[string][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	res := make(map[string][]string, 420000)
	sc := bufio.NewScanner(f)
	buf := make([]byte, 0, 256*1024)
	sc.Buffer(buf, 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		word := strings.TrimSpace(parts[0])
		if word == "" {
			continue
		}
		fields := strings.Fields(parts[1])
		runes := []rune(word)
		if len(fields) != len(runes) {
			continue
		}
		syls := make([]string, len(fields))
		valid := true
		for i, fl := range fields {
			ns := NormalizeSyllable(fl)
			if !IsValidSyllable(ns) {
				valid = false
				break
			}
			syls[i] = ns
		}
		if valid {
			res[word] = syls
		}
	}
	return res, sc.Err()
}

// WordToPinyin resolves the most accurate syllable sequence for a Chinese word using phrase dict + longest subphrase + char dict.
func WordToPinyin(word string, phraseDict map[string][]string, charDict map[rune][]string) ([]string, bool) {
	if syls, ok := phraseDict[word]; ok {
		return syls, true
	}
	runes := []rune(word)
	n := len(runes)
	if n == 0 {
		return nil, false
	}
	if n == 1 {
		if list, ok := charDict[runes[0]]; ok && len(list) > 0 {
			return []string{list[0]}, true
		}
		return nil, false
	}
	out := make([]string, 0, n)
	i := 0
	for i < n {
		matched := false
		maxL := n - i
		if maxL > 6 {
			maxL = 6
		}
		for l := maxL; l >= 2; l-- {
			sub := string(runes[i : i+l])
			if syls, ok := phraseDict[sub]; ok {
				out = append(out, syls...)
				i += l
				matched = true
				break
			}
		}
		if !matched {
			list, ok := charDict[runes[i]]
			if !ok || len(list) == 0 {
				return nil, false
			}
			out = append(out, list[0])
			i++
		}
	}
	return out, true
}

// Edge represents a syllable or abbreviation token spanning [Start, End) in normalized input.
type Edge struct {
	Start        int
	End          int
	Syllable     string // canonical syllable, or prefix/initial if IsPrefix/IsInitial
	Raw          string // original input slice when different from Syllable (e.g. "gon" for "gong")
	IsInitial    bool
	IsPrefix     bool
	IsCorrection bool // true for non-canonical typo/omission edges like "gon" -> "gong"
	Penalty      float64
}

// CleanInput normalizes raw ASCII user input (lowercase, keep a-z and apostrophe separator).
func CleanInput(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	b.Grow(len(raw))
	prevSep := true
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= 'a' && c <= 'z' {
			b.WriteByte(c)
			prevSep = false
		} else if (c == '\'' || c == ' ') && !prevSep {
			b.WriteByte('\'')
			prevSep = true
		}
	}
	s := b.String()
	return strings.TrimRight(s, "'")
}

// BuildSyllableLattice builds all valid full syllable spans starting at each byte offset of cleaned input.
// Separators (') force syllable boundaries and are skipped across.
func BuildSyllableLattice(clean string) [][]Edge {
	n := len(clean)
	edges := make([][]Edge, n)
	for i := 0; i < n; i++ {
		if clean[i] == '\'' {
			continue
		}
		// Match full canonical syllables starting at i without crossing '\''
		maxEnd := i + maxSyllableLen
		if maxEnd > n {
			maxEnd = n
		}
		for j := i + 1; j <= maxEnd; j++ {
			if clean[j-1] == '\'' {
				break
			}
			sub := clean[i:j]
			if fullSyllableSet[sub] {
				nextPos := j
				if nextPos < n && clean[nextPos] == '\'' {
					nextPos++
				}
				edges[i] = append(edges[i], Edge{
					Start:    i,
					End:      nextPos,
					Syllable: sub,
				})
			} else if j < n {
				// Non-final unambiguous missing-'g' prefix (e.g. "gon" -> "gong" in "gonn" / "gonneng",
				// "zhon" -> "zhong" in "zhonw" / "zhonguo", "din" -> "ding" in "dinw").
				if corr, ok := missingGCorrections[sub]; ok {
					// Skip when clean[j] is already the completing 'g' of the exact syllable (e.g. "gongneng", "zhongguo"),
					// UNLESS that 'g' immediately starts the next vowel-following syllable (e.g. "zhonguo" -> zhon+guo,
					// "gongong" -> gon+gong, "dinge" -> din+ge).
					if clean[j] == 'g' && (j+1 == n || clean[j+1] == '\'' || !isASCIIVowelByte(clean[j+1])) {
						continue
					}
					// For din/tin/len/ten (whose stem di/ti/le/te is a valid syllable), only emit when
					// the following char is NOT a vowel so "dina" (di+na) and "tineng" (ti+neng) stay intact.
					stemValid := len(sub) >= 2 && fullSyllableSet[sub[:len(sub)-1]] && sub[len(sub)-2] != 'o'
					if !stemValid || clean[j] == '\'' || !isASCIIVowelByte(clean[j]) {
						nextPos := j
						if nextPos < n && clean[nextPos] == '\'' {
							nextPos++
						}
						edges[i] = append(edges[i], Edge{
							Start:        i,
							End:          nextPos,
							Syllable:     corr,
							Raw:          sub,
							IsCorrection: true,
							Penalty:      -0.65,
						})
					}
				}
			}
		}
		// Check if trailing substring [i..n) has no separator and is a valid syllable prefix (e.g., typing "zh", "ch", "sh", "t", "n", "m", "gon")
		if !strings.ContainsRune(clean[i:], '\'') && n-i <= maxSyllableLen {
			sub := clean[i:]
			if !fullSyllableSet[sub] {
				if matches := syllablePrefixes[sub]; len(matches) > 0 {
					edges[i] = append(edges[i], Edge{
						Start:    i,
						End:      n,
						Syllable: sub,
						IsPrefix: true,
						Penalty:  -0.3,
					})
				}
			}
		}
		// Sort longer matches first for clean iteration
		sort.Slice(edges[i], func(a, b int) bool {
			return edges[i][a].End > edges[i][b].End
		})
	}
	return edges
}

// SegmentCleanInput splits clean input into canonical syllable sequences (top-K greedy/DP paths) for display.
func BestSyllableSplit(clean string) []string {
	n := len(clean)
	if n == 0 {
		return nil
	}
	edges := BuildSyllableLattice(clean)
	// DP minimizing number of syllables (prefers longer valid syllables like "xian" over "xi"+"an" only slightly,
	// with fallback to single char initials if unsegmented).
	const inf = 1e9
	dp := make([]float64, n+1)
	prev := make([]int, n+1)
	tok := make([]string, n+1)
	for i := 1; i <= n; i++ {
		dp[i] = inf
	}
	for i := 0; i < n; i++ {
		if dp[i] >= inf {
			continue
		}
		if clean[i] == '\'' {
			if dp[i] < dp[i+1] {
				dp[i+1] = dp[i]
				prev[i+1] = i
				tok[i+1] = ""
			}
			continue
		}
		for _, e := range edges[i] {
			cost := 1.0
			tokStr := e.Syllable
			if e.Raw != "" {
				tokStr = e.Raw
			}
			if e.IsCorrection {
				cost = 1.8
			} else if e.IsPrefix {
				cost = 1.5
			}
			if dp[i]+cost < dp[e.End] {
				dp[e.End] = dp[i] + cost
				prev[e.End] = i
				tok[e.End] = tokStr
			}
		}
		// Single initial fallback
		nextPos := i + 1
		if nextPos < n && clean[nextPos] == '\'' {
			nextPos++
		}
		if dp[i]+3.0 < dp[nextPos] {
			dp[nextPos] = dp[i] + 3.0
			prev[nextPos] = i
			tok[nextPos] = clean[i : i+1]
		}
	}
	var rev []string
	for cur := n; cur > 0; cur = prev[cur] {
		if tok[cur] != "" {
			rev = append(rev, tok[cur])
		}
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev
}
