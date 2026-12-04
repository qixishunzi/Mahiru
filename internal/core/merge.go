package core

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Ports of the optional Xray services, on 127.0.0.1 only.
const (
	XrayAPIPort     = 10085
	XrayMetricsPort = 11111
)

// XrayServices are the gRPC API services turned on with the API;
// ObservatoryService is added when the configuration has an observatory
// (Xray refuses it otherwise).
var XrayServices = []any{"HandlerService", "LoggerService", "StatsService", "RoutingService"}

// XrayAPIServices returns the services for a configuration.
func XrayAPIServices(cfg json.RawMessage) []any {
	var top map[string]json.RawMessage
	_ = json.Unmarshal(cfg, &top) // a configuration that does not parse fails later, when merged
	out := append([]any{}, XrayServices...)
	if top["observatory"] != nil || top["burstObservatory"] != nil {
		out = append(out, "ObservatoryService")
	}
	return out
}

// xrayTopKeys are the sections of an Xray configuration.
var xrayTopKeys = map[string]bool{"log": true, "api": true, "dns": true, "routing": true, "policy": true, "inbounds": true,
	"outbounds": true, "transport": true, "stats": true, "reverse": true, "fakedns": true, "metrics": true,
	"observatory": true, "burstObservatory": true}

// ValidateXrayOverrides checks a custom configuration before it is stored:
// an object of Xray sections whose inbounds / outbounds / balancers are
// objects. Xray itself checks the rest when the agent applies it (a
// configuration it rejects is rolled back).
func ValidateXrayOverrides(o map[string]any) error {
	var bad []string
	for k := range o {
		if !xrayTopKeys[k] {
			bad = append(bad, k)
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("unknown Xray section %s", strings.Join(bad, ", "))
	}
	check := func(name string, v any) error {
		if v == nil {
			return nil
		}
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s must be an array", name)
		}
		for i, x := range arr {
			if _, ok := x.(map[string]any); !ok {
				return fmt.Errorf("%s[%d] must be an object", name, i)
			}
		}
		return nil
	}
	for _, k := range []string{"inbounds", "outbounds"} {
		if err := check(k, o[k]); err != nil {
			return err
		}
	}
	if r, ok := o["routing"]; ok && r != nil {
		rm, ok := r.(map[string]any)
		if !ok {
			return fmt.Errorf("routing must be an object")
		}
		for _, k := range []string{"rules", "balancers"} {
			if err := check("routing."+k, rm[k]); err != nil {
				return err
			}
		}
	}
	for _, k := range []string{"log", "api", "dns", "policy", "stats", "metrics", "observatory", "burstObservatory", "transport", "reverse"} {
		if v, ok := o[k]; ok && v != nil {
			if _, isObj := v.(map[string]any); !isObj {
				return fmt.Errorf("%s must be an object", k)
			}
		}
	}
	return nil
}

// MergeXray merges a custom configuration over a compiled one:
//   - objects merge key by key; null removes a key; other values replace;
//   - inbounds, outbounds and routing.balancers merge by tag: an entry with
//     the tag of a compiled one is merged into it, others are added at the end;
//   - routing.rules from the custom configuration go before the compiled rules.
//
// Traffic statistics stay on whatever the custom configuration says: users'
// traffic is counted from them.
func MergeXray(compiled json.RawMessage, over map[string]any) (json.RawMessage, error) {
	if len(over) == 0 {
		return compiled, nil
	}
	var base map[string]any
	if err := json.Unmarshal(compiled, &base); err != nil {
		return nil, err
	}
	// a deep copy: the merge must not alias the stored overrides
	raw, err := json.Marshal(over)
	if err != nil {
		return nil, err
	}
	var o map[string]any
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	for k, v := range o {
		switch k {
		case "inbounds", "outbounds":
			base[k] = mergeTagged(base[k], v)
		case "routing":
			rb, _ := base[k].(map[string]any)
			ro, ok := v.(map[string]any)
			if rb == nil || !ok {
				setOrDelete(base, k, v)
				continue
			}
			for rk, rv := range ro {
				switch rk {
				case "rules":
					extra, _ := rv.([]any)
					cur, _ := rb[rk].([]any)
					rb[rk] = append(append([]any{}, extra...), cur...)
				case "balancers":
					rb[rk] = mergeTagged(rb[rk], rv)
				default:
					mergeKey(rb, rk, rv)
				}
			}
		default:
			mergeKey(base, k, v)
		}
	}
	keepStats(base)
	return json.Marshal(base)
}

func setOrDelete(m map[string]any, k string, v any) {
	if v == nil {
		delete(m, k)
		return
	}
	m[k] = v
}

func mergeKey(m map[string]any, k string, v any) {
	bo, bok := m[k].(map[string]any)
	oo, ook := v.(map[string]any)
	if bok && ook {
		for kk, vv := range oo {
			mergeKey(bo, kk, vv)
		}
		return
	}
	setOrDelete(m, k, v)
}

func mergeTagged(base, over any) any {
	ov, ok := over.([]any)
	if !ok {
		return over
	}
	bv, _ := base.([]any)
	out := append([]any{}, bv...)
	idx := map[string]int{}
	for i, x := range out {
		if m, ok := x.(map[string]any); ok {
			if t, _ := m["tag"].(string); t != "" {
				idx[t] = i
			}
		}
	}
	for _, x := range ov {
		m, _ := x.(map[string]any)
		t, _ := m["tag"].(string)
		if i, found := idx[t]; found && t != "" {
			if bm, ok := out[i].(map[string]any); ok {
				for k, v := range m {
					mergeKey(bm, k, v)
				}
				continue
			}
		}
		out = append(out, x)
	}
	return out
}

// keepStats puts back what user traffic accounting needs.
func keepStats(cfg map[string]any) {
	if _, ok := cfg["stats"].(map[string]any); !ok {
		cfg["stats"] = map[string]any{}
	}
	pol, _ := cfg["policy"].(map[string]any)
	if pol == nil {
		pol = map[string]any{}
		cfg["policy"] = pol
	}
	levels, _ := pol["levels"].(map[string]any)
	if levels == nil {
		levels = map[string]any{}
		pol["levels"] = levels
	}
	l0, _ := levels["0"].(map[string]any)
	if l0 == nil {
		l0 = map[string]any{}
		levels["0"] = l0
	}
	l0["statsUserUplink"], l0["statsUserDownlink"] = true, true
	sys, _ := pol["system"].(map[string]any)
	if sys == nil {
		sys = map[string]any{}
		pol["system"] = sys
	}
	for _, k := range []string{"statsInboundUplink", "statsInboundDownlink", "statsOutboundUplink", "statsOutboundDownlink"} {
		sys[k] = true
	}
}
