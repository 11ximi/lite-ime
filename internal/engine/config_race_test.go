package engine_test

import (
	"sync"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
)

func TestConcurrentConfigUpdates(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = eng.Decode("nihao")
					_ = eng.SplitDisplay("jintiantianqizhenhao")
					_ = eng.Options()
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		schemes := []shuangpin.SchemeName{shuangpin.SchemeFull, shuangpin.SchemeXiaohe, shuangpin.SchemeZRM, shuangpin.SchemeMS}
		for i := 0; i < 400; i++ {
			_ = eng.SetScheme(schemes[i%len(schemes)])
			if i%2 == 0 {
				eng.SetFuzzy(pinyin.CommonFuzzyConfig())
			} else {
				eng.SetFuzzy(pinyin.FuzzyConfig{})
			}
		}
		close(stop)
	}()
	wg.Wait()
}
