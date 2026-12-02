package subscription

import "testing"

func TestWithFlag(t *testing.T) {
	for _, c := range []struct{ name, cc, want string }{
		{"HK 45 VLESS", "hk", "🇭🇰 HK 45 VLESS"},
		{"🇺🇸 US 216", "US", "🇺🇸 US 216"},
		{"Plain", "", "Plain"},
		{"Bad", "X1", "Bad"},
	} {
		if got := withFlag(c.name, c.cc); got != c.want {
			t.Errorf("withFlag(%q, %q) = %q, want %q", c.name, c.cc, got, c.want)
		}
	}
}
