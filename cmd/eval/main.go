package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

type testCase struct {
	pinyin string
	expect string
	cat    string
}

var curatedTests = []testCase{
	// Daily chat (WeChat style)
	{"jintiantianqizhenhao", "今天天气真好", "chat"},
	{"wanshangchishenme", "晚上吃什么", "chat"},
	{"nizaiganma", "你在干嘛", "chat"},
	{"haodemeiwenti", "好的没问题", "chat"},
	{"mingtianjidiankaihui", "明天几点开会", "chat"},
	{"woxianquxigezao", "我先去洗个澡", "chat"},
	{"zhegezhenhaoyong", "这个真好用", "chat"},
	{"denghuierwogeini", "等会儿我给你", "chat"},
	{"niyijingdaolema", "你已经到了吗", "chat"},
	{"buhaoyisigangcaizaishangban", "不好意思刚才在上班", "chat"},
	{"xiexienidebangmang", "谢谢你的帮忙", "chat"},
	{"zhoumoyoukongyiqichifanma", "周末有空一起吃饭吗", "chat"},
	{"wojuedezhegefanganbucuo", "我觉得这个方案不错", "chat"},
	{"shijianlaidejimazhenlaibuji", "时间来得及吗真来不及", "chat"},
	{"kuaidianhuilaiba", "快点回来吧", "chat"},
	{"nizhexietianmangbumang", "你这些天忙不忙", "chat"},
	{"wohaizaijiaban", "我还在加班", "chat"},
	{"dengwoyixiamashanghao", "等我一下马上好", "chat"},
	{"nizhendetailihaile", "你真的太厉害了", "chat"},
	{"wobuzhidaozenmeshuo", "我不知道怎么说", "chat"},

	// Work / Tech / Office
	{"bangwokankanzhegejiekou", "帮我看看这个接口", "work"},
	{"xuyaochongxinfabu", "需要重新发布", "work"},
	{"shujukuchaxunyouhua", "数据库查询优化", "work"},
	{"jintianxiawutijiaodaima", "今天下午提交代码", "work"},
	{"neicunzhanyongtaigaole", "内存占用太高了", "work"},
	{"ceshihuanjingyijingbushuhaole", "测试环境已经部署好了", "work"},
	{"zhegewentixuyaojinkuaijiejue", "这个问题需要尽快解决", "work"},
	{"qingfayifenzuixindewendang", "请发一份最新的文档", "work"},
	{"xiangmujinduzhengchangtuijin", "项目进度正常推进", "work"},
	{"xitongxingnengtishengmingxian", "系统性能提升明显", "work"},

	// Polyphones & Tricky Segmentation
	{"quxianyinhangquqian", "去西安银行取钱", "tricky"},
	{"chongqinghuoguozhenhaochi", "重庆火锅真好吃", "tricky"},
	{"tingyinyuefangsongyixia", "听音乐放松一下", "tricky"},
	{"zhegefanganfeichangheli", "这个方案非常合理", "tricky"},
	{"wofanganyixieguanggao", "我反感一些广告", "tricky"},
	{"xihuanlvyouhepaizhao", "喜欢旅游和拍照", "tricky"},
	{"zhongyaodeshiqingshuosanbian", "重要的事情说三遍", "tricky"},
	{"chuliwanlejiugaosuni", "处理完了就告诉你", "tricky"},
	{"haizimenzhangdale", "孩子们长大了", "tricky"},
	{"zhetiaoluhenchang", "这条路很长", "tricky"},

	// Abbreviations (简拼)
	{"zg", "中国", "abbrev"},
	{"bj", "北京", "abbrev"},
	{"rmb", "人民币", "abbrev"},
	{"jttq", "今天天气", "abbrev"},
	{"wsm", "为什么", "abbrev"},
	{"bhys", "不好意思", "abbrev"},
	{"sjd", "时间的", "abbrev"},
	{"bzd", "不知道", "abbrev"},
}

func main() {
	modelPath := flag.String("model", "data/lite-ime.lm", "path to trained .lm model")
	rawDir := flag.String("raw", "data/raw", "raw dir containing lccc_test.jsonl.gz and pinyin dicts")
	unseenLimit := flag.Int("unseen", 500, "number of unseen held-out LCCC test sentences to evaluate")
	flag.Parse()

	t0 := time.Now()
	m, err := model.LoadFile(*modelPath)
	if err != nil {
		panic(err)
	}
	loadMs := float64(time.Since(t0).Microseconds()) / 1000.0
	fmt.Printf("=== Lite-IME Model Benchmark ===\n")
	fmt.Printf("Model: %s (%.2f MB) | Load time: %.2f ms\n", *modelPath, float64(m.SizeBytes())/1024/1024, loadMs)
	fmt.Printf("Vocab: %d | PinyinKeys: %d | InitKeys: %d | Bigrams: %d | Trigrams: %d\n\n",
		m.VocabCount, m.PinyinKeyCount, m.InitKeyCount, m.BigramCount, m.TrigramCount)

	eng := engine.New(m, engine.DefaultOptions())

	// 1. Curated real-world sentences
	fmt.Println("--- 1. Curated Daily / Work / Polyphone / Abbrev Tests ---")
	curTop1 := 0
	curTop5 := 0
	curChars, curCharHit := 0, 0
	var latencies []time.Duration

	for _, tc := range curatedTests {
		ts := time.Now()
		cands := eng.Decode(tc.pinyin)
		lat := time.Since(ts)
		latencies = append(latencies, lat)

		top1 := ""
		if len(cands) > 0 {
			top1 = cands[0].Text
		}
		hit1 := top1 == tc.expect
		hit5 := false
		for i := 0; i < len(cands) && i < 5; i++ {
			if cands[i].Text == tc.expect {
				hit5 = true
				break
			}
		}
		if hit1 {
			curTop1++
		}
		if hit5 {
			curTop5++
		}
		if tc.cat != "abbrev" {
			er := []rune(tc.expect)
			gr := []rune(top1)
			curChars += len(er)
			for i := 0; i < len(er) && i < len(gr); i++ {
				if er[i] == gr[i] {
					curCharHit++
				}
			}
		}
		mark := "OK  "
		if !hit1 {
			if hit5 {
				mark = "TOP5"
			} else {
				mark = "MISS"
			}
		}
		var alts []string
		for i := 0; i < len(cands) && i < 3; i++ {
			alts = append(alts, cands[i].Text)
		}
		fmt.Printf("[%s] %-32s => %-18s (expect: %-16s) | top3: %v  (%.2fms)\n",
			mark, tc.pinyin, top1, tc.expect, alts, float64(lat.Microseconds())/1000.0)
	}
	fmt.Printf("\nCurated Summary: Top-1=%d/%d (%.1f%%), Top-5=%d/%d (%.1f%%), CharAcc=%.1f%%\n\n",
		curTop1, len(curatedTests), 100*float64(curTop1)/float64(len(curatedTests)),
		curTop5, len(curatedTests), 100*float64(curTop5)/float64(len(curatedTests)),
		100*float64(curCharHit)/float64(curChars))

	// 2. Unseen held-out LCCC test sentences
	testPath := filepath.Join(*rawDir, "lccc_test.jsonl.gz")
	charPy, err1 := pinyin.LoadCharPinyin(filepath.Join(*rawDir, "pinyin.txt"))
	phrasePy, err2 := pinyin.LoadPhrasePinyin(filepath.Join(*rawDir, "large_pinyin.txt"))
	if err1 == nil && err2 == nil {
		if f, err := os.Open(testPath); err == nil {
			defer f.Close()
			gz, _ := gzip.NewReader(f)
			defer gz.Close()
			sc := bufio.NewScanner(gz)

			var unseenSent, unseenTop1, unseenTop5 int
			var unseenChars, unseenCharHit int
			var sampleMisses []string

			for sc.Scan() && unseenSent < *unseenLimit {
				var utts []string
				if err := json.Unmarshal(sc.Bytes(), &utts); err != nil {
					continue
				}
				for _, u := range utts {
					if unseenSent >= *unseenLimit {
						break
					}
					clause := extractFirstCleanClause(u)
					rl := len([]rune(clause))
					if rl < 4 || rl > 14 {
						continue
					}
					syls, ok := pinyin.WordToPinyin(clause, phrasePy, charPy)
					if !ok || len(syls) != rl {
						continue
					}
					py := strings.Join(syls, "")
					ts := time.Now()
					cands := eng.Decode(py)
					latencies = append(latencies, time.Since(ts))

					unseenSent++
					top1 := ""
					if len(cands) > 0 {
						top1 = cands[0].Text
					}
					if top1 == clause {
						unseenTop1++
					} else if len(sampleMisses) < 12 {
						sampleMisses = append(sampleMisses, fmt.Sprintf("  %s => %s (expect: %s)", py, top1, clause))
					}
					for i := 0; i < len(cands) && i < 5; i++ {
						if cands[i].Text == clause {
							unseenTop5++
							break
						}
					}
					er := []rune(clause)
					gr := []rune(top1)
					unseenChars += len(er)
					for i := 0; i < len(er) && i < len(gr); i++ {
						if er[i] == gr[i] {
							unseenCharHit++
						}
					}
				}
			}
			fmt.Printf("--- 2. Unseen Held-Out LCCC Dialogue Test (%d sentences, 4~14 chars) ---\n", unseenSent)
			fmt.Printf("Sentence Top-1: %d/%d (%.1f%%)\n", unseenTop1, unseenSent, 100*float64(unseenTop1)/float64(unseenSent))
			fmt.Printf("Sentence Top-5: %d/%d (%.1f%%)\n", unseenTop5, unseenSent, 100*float64(unseenTop5)/float64(unseenSent))
			fmt.Printf("Character Acc : %d/%d (%.1f%%)\n", unseenCharHit, unseenChars, 100*float64(unseenCharHit)/float64(unseenChars))
			if len(sampleMisses) > 0 {
				fmt.Println("Sample misses:")
				for _, s := range sampleMisses {
					fmt.Println(s)
				}
			}
		}
	}

	// Latency percentiles
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	if len(latencies) > 0 {
		p50 := latencies[len(latencies)*50/100]
		p95 := latencies[len(latencies)*95/100]
		p99 := latencies[len(latencies)*99/100]
		fmt.Printf("\n--- 3. Decode Latency (%d queries) ---\n", len(latencies))
		fmt.Printf("p50 = %.2f ms | p95 = %.2f ms | p99 = %.2f ms\n",
			float64(p50.Microseconds())/1000.0,
			float64(p95.Microseconds())/1000.0,
			float64(p99.Microseconds())/1000.0)
	}
}

func extractFirstCleanClause(s string) string {
	var buf []rune
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r >= 0x4E00 && r <= 0x9FFF {
			buf = append(buf, r)
		} else if r == ' ' && len(buf) > 0 && i+1 < len(runes) && runes[i+1] >= 0x4E00 && runes[i+1] <= 0x9FFF {
			continue
		} else if len(buf) >= 4 {
			break
		} else {
			buf = buf[:0]
		}
	}
	return string(buf)
}
