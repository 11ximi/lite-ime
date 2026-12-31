package i18n

import "testing"

// Windows/macOS report preferred UI languages as BCP 47 tags such as
// "zh-Hans-CN" or "zh-CN". Following the system must pick Chinese for them.
func TestResolveFollowsSystemPreferredLanguages(t *testing.T) {
	cases := []struct {
		prefs []string
		want  string
	}{
		{[]string{"zh-Hans-CN", "en-US"}, Chinese},
		{[]string{"zh-CN"}, Chinese},
		{[]string{"ja-JP", "zh-Hans-CN"}, Chinese},
		{[]string{"en-US", "zh-CN"}, English},
		{nil, English},
	}
	for _, c := range cases {
		if got := Resolve(System, c.prefs); got != c.want {
			t.Errorf("Resolve(system, %q) = %q, want %q", c.prefs, got, c.want)
		}
	}
	if got := Resolve(English, []string{"zh-CN"}); got != English {
		t.Errorf("explicit English setting must win, got %q", got)
	}
}
