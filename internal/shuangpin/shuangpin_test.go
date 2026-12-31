package shuangpin

import "testing"

func TestShuangpinDecoding(t *testing.T) {
	// Xiaohe: jin=jb, tian=tm, zhong=vs, guo=go, ce=ce, shi=ui, an=an, ang=ah, lv=lv, lve=lt
	xh, err := Get(SchemeXiaohe)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		code string
		want string
	}{
		{"jb", "jin"},
		{"tm", "tian"},
		{"vs", "zhong"},
		{"go", "guo"},
		{"ui", "shi"},
		{"ah", "ang"},
		{"lv", "lv"},
		{"lt", "lve"},
		{"ig", "cheng"},
	}
	for _, tc := range cases {
		got := xh.DecodePair(tc.code)
		found := false
		for _, s := range got {
			if s == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("xiaohe DecodePair(%q) = %v, want %q", tc.code, got, tc.want)
		}
	}

	// ZRM: jin=jn, tian=tm, zhong=vs, guo=go, shi=ui
	zrm, err := Get(SchemeZRM)
	if err != nil {
		t.Fatal(err)
	}
	if got := zrm.DecodePair("jn"); len(got) == 0 || got[0] != "jin" {
		t.Errorf("zrm DecodePair(jn) = %v, want jin", got)
	}

	// MS: ding = d; , zhong = vs, ang = oh
	ms, err := Get(SchemeMS)
	if err != nil {
		t.Fatal(err)
	}
	if got := ms.DecodePair("d;"); len(got) == 0 || got[0] != "ding" {
		t.Errorf("ms DecodePair(d;) = %v, want ding", got)
	}
	if got := ms.DecodePair("oh"); len(got) == 0 || got[0] != "ang" {
		t.Errorf("ms DecodePair(oh) = %v, want ang", got)
	}
}
