package format

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Flag emoji stay readable in YAML output (yaml.v3 escapes them as
// \UXXXXXXXX) and every name still parses back to itself, including text
// that literally contains a backslash and "U".
func TestYAMLKeepsEmoji(t *testing.T) {
	names := []string{"🇭🇰 HK 香港 01", "plain", `odd \U0001F1ED text`, `two \\U0001F1ED`}
	list := make([]any, 0, len(names))
	for _, n := range names {
		list = append(list, (&omap{}).set("name", n))
	}
	body, err := encodeYAML((&omap{}).set("proxies", list))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "🇭🇰 HK 香港 01") || strings.Contains(string(body), `\U0001F1ED\U0001F1F0`) {
		t.Fatalf("emoji escaped:\n%s", body)
	}
	var back struct {
		Proxies []struct{ Name string } `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(body, &back); err != nil {
		t.Fatalf("%v\n%s", err, body)
	}
	for i, n := range names {
		if back.Proxies[i].Name != n {
			t.Fatalf("name %d: %q, want %q\n%s", i, back.Proxies[i].Name, n, body)
		}
	}

	// a scalar kept from a template is shared between renders: left as it was
	shared := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "🇯🇵 东京"}
	for i := 0; i < 2; i++ {
		out, err := encodeYAML((&omap{}).set("name", shared))
		if err != nil || !strings.Contains(string(out), "🇯🇵 东京") || shared.Value != "🇯🇵 东京" {
			t.Fatalf("render %d: %v %q (node %q)", i, err, out, shared.Value)
		}
	}
}
