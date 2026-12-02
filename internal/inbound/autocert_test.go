package inbound

import "testing"

func TestCertificateCovers(t *testing.T) {
	cases := []struct {
		names []string
		host  string
		want  bool
	}{
		{[]string{"jp.example.com"}, "jp.example.com", true},
		{[]string{"JP.Example.com."}, "jp.example.com", true},
		{[]string{"*.example.com"}, "jp.example.com", true},
		{[]string{"*.example.com"}, "a.jp.example.com", false},
		{[]string{"*.example.com"}, "example.com", false},
		{[]string{"203.0.113.7"}, "203.0.113.7", true},
		{[]string{"*.0.113.7"}, "203.0.113.7", false},
		{[]string{"other.example.com"}, "jp.example.com", false},
	}
	for _, c := range cases {
		if got := covers(c.names, c.host); got != c.want {
			t.Errorf("covers(%v, %q) = %v, want %v", c.names, c.host, got, c.want)
		}
	}
}
