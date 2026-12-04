package core

import (
	"encoding/json"
	"testing"
)

func TestMergeXray(t *testing.T) {
	compiled := json.RawMessage(`{"log":{"loglevel":"warning","access":"none"},
	 "inbounds":[{"tag":"in1","port":443,"settings":{"clients":[{"id":"a"}]}}],
	 "outbounds":[{"tag":"direct","protocol":"freedom"},{"tag":"block","protocol":"blackhole"}],
	 "routing":{"domainStrategy":"AsIs","rules":[{"outboundTag":"block","ip":["geoip:private"]}],"balancers":[{"tag":"b1","selector":["o-"]}]},
	 "stats":{},"policy":{"levels":{"0":{"statsUserUplink":true,"statsUserDownlink":true}}}}`)
	over := map[string]any{
		"log":       map[string]any{"loglevel": "debug", "access": nil},
		"inbounds":  []any{map[string]any{"tag": "in1", "sniffing": map[string]any{"enabled": true}}, map[string]any{"tag": "extra", "port": 9}},
		"outbounds": []any{map[string]any{"tag": "warp2", "protocol": "freedom"}},
		"routing": map[string]any{"rules": []any{map[string]any{"outboundTag": "warp2", "domain": []any{"x.com"}}},
			"balancers": []any{map[string]any{"tag": "b1", "fallbackTag": "direct"}}},
		"policy": map[string]any{"levels": map[string]any{"0": map[string]any{"statsUserUplink": false, "handshake": 5}}},
		"stats":  nil,
	}
	raw, err := MergeXray(compiled, over)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(raw, &m)
	lg := m["log"].(map[string]any)
	if lg["loglevel"] != "debug" || lg["access"] != nil {
		t.Fatalf("log: %v", lg)
	}
	ins := m["inbounds"].([]any)
	in1 := ins[0].(map[string]any)
	if len(ins) != 2 || in1["port"] != float64(443) || in1["sniffing"] == nil || in1["settings"] == nil {
		t.Fatalf("inbounds: %v", ins)
	}
	outs := m["outbounds"].([]any)
	if len(outs) != 3 || outs[0].(map[string]any)["tag"] != "direct" {
		t.Fatalf("outbounds keep the default first: %v", outs)
	}
	rt := m["routing"].(map[string]any)
	rules := rt["rules"].([]any)
	if len(rules) != 2 || rules[0].(map[string]any)["outboundTag"] != "warp2" || rt["domainStrategy"] != "AsIs" {
		t.Fatalf("custom rules go first: %v", rt)
	}
	if b := rt["balancers"].([]any)[0].(map[string]any); b["fallbackTag"] != "direct" || b["selector"] == nil {
		t.Fatalf("balancer merged by tag: %v", b)
	}
	l0 := m["policy"].(map[string]any)["levels"].(map[string]any)["0"].(map[string]any)
	if l0["statsUserUplink"] != true || l0["handshake"] != float64(5) || m["stats"] == nil {
		t.Fatalf("user traffic stats must stay on: %v %v", l0, m["stats"])
	}
	if over["log"].(map[string]any)["access"] != nil || len(over["inbounds"].([]any)) != 2 {
		t.Fatal("the stored overrides must not change")
	}
}

func TestValidateXrayOverrides(t *testing.T) {
	ok := []map[string]any{{}, {"log": map[string]any{}}, {"routing": map[string]any{"rules": []any{map[string]any{}}}}}
	for _, o := range ok {
		if err := ValidateXrayOverrides(o); err != nil {
			t.Fatalf("%v: %v", o, err)
		}
	}
	bad := []map[string]any{{"foo": 1}, {"inbounds": map[string]any{}}, {"outbounds": []any{"x"}}, {"routing": []any{}}, {"log": "debug"}}
	for _, o := range bad {
		if ValidateXrayOverrides(o) == nil {
			t.Fatalf("%v must be rejected", o)
		}
	}
}
