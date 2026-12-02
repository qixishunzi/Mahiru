package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// omap is an insertion ordered map used to build documents so that the
// rendered YAML / JSON keeps a stable, human friendly key order.
type omap struct{ kvs []kv }

type kv struct {
	k string
	v any
}

func newMap() *omap { return &omap{} }

func (m *omap) set(k string, v any) *omap {
	for i := range m.kvs {
		if m.kvs[i].k == k {
			m.kvs[i].v = v
			return m
		}
	}
	m.kvs = append(m.kvs, kv{k, v})
	return m
}

// insertBefore adds k in front of the key before (at the end when before is
// missing); an existing k is only updated.
func (m *omap) insertBefore(before, k string, v any) {
	if _, ok := m.get(k); ok {
		m.set(k, v)
		return
	}
	for i, e := range m.kvs {
		if e.k == before {
			m.kvs = append(m.kvs[:i], append([]kv{{k, v}}, m.kvs[i:]...)...)
			return
		}
	}
	m.kvs = append(m.kvs, kv{k, v})
}

func (m *omap) get(k string) (any, bool) {
	for _, e := range m.kvs {
		if e.k == k {
			return e.v, true
		}
	}
	return nil, false
}

func (m *omap) del(k string) {
	for i, e := range m.kvs {
		if e.k == k {
			m.kvs = append(m.kvs[:i], m.kvs[i+1:]...)
			return
		}
	}
}

// str sets a non-empty string (clients reject empty values).
func (m *omap) str(k, v string) *omap {
	if v != "" {
		m.set(k, v)
	}
	return m
}

// num sets a non-zero integer.
func (m *omap) num(k string, v int) *omap {
	if v != 0 {
		m.set(k, v)
	}
	return m
}

// flag sets a true boolean.
func (m *omap) flag(k string, v bool) *omap {
	if v {
		m.set(k, true)
	}
	return m
}

// list sets a non-empty string list (empty entries removed).
func (m *omap) list(k string, v []string) *omap {
	var out []string
	for _, s := range v {
		if s != "" {
			out = append(out, s)
		}
	}
	if len(out) > 0 {
		m.set(k, out)
	}
	return m
}

// sub sets a non-empty nested map.
func (m *omap) sub(k string, v *omap) *omap {
	if v != nil && len(v.kvs) > 0 {
		m.set(k, v)
	}
	return m
}

// fromAny converts generic maps (e.g. Options.DNS) into omaps with sorted keys.
func fromAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		m := newMap()
		for _, k := range keys {
			m.set(k, fromAny(t[k]))
		}
		return m
	case map[any]any:
		conv := make(map[string]any, len(t))
		for k, val := range t {
			conv[fmt.Sprint(k)] = val
		}
		return fromAny(conv)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = fromAny(e)
		}
		return out
	}
	return v
}

// ---------------------------------------------------------------------------
// YAML
// ---------------------------------------------------------------------------

func scalar(tag, value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
}

func toYAMLNode(v any) (*yaml.Node, error) {
	switch t := v.(type) {
	case *yaml.Node: // scalars taken verbatim from a YAML override
		return t, nil
	case *omap:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, e := range t.kvs {
			val, err := toYAMLNode(e.v)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, scalar("!!str", e.k), val)
		}
		return n, nil
	case map[string]any, map[any]any:
		return toYAMLNode(fromAny(t))
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, e := range t {
			c, err := toYAMLNode(e)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, c)
		}
		return n, nil
	case []string:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, e := range t {
			n.Content = append(n.Content, scalar("!!str", e))
		}
		return n, nil
	case []int:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, e := range t {
			n.Content = append(n.Content, scalar("!!int", strconv.Itoa(e)))
		}
		return n, nil
	case string:
		// The encoder quotes values that would otherwise resolve to another type.
		return scalar("!!str", t), nil
	case bool:
		return scalar("!!bool", strconv.FormatBool(t)), nil
	case int:
		return scalar("!!int", strconv.Itoa(t)), nil
	case int64:
		return scalar("!!int", strconv.FormatInt(t, 10)), nil
	case nil:
		return scalar("!!null", "null"), nil
	}
	n := &yaml.Node{}
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	return n, nil
}

func encodeYAML(doc *omap) ([]byte, error) {
	n, err := toYAMLNode(doc)
	if err != nil {
		return nil, err
	}
	return EncodeYAMLNode(n)
}

// EncodeYAMLNode writes a YAML tree with two-space indents, flag emoji and
// other characters outside the Basic Multilingual Plane left readable.
func EncodeYAMLNode(n *yaml.Node) ([]byte, error) {
	n, protected := protectAstral(n)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	if !protected {
		return buf.Bytes(), nil
	}
	return astralToken.ReplaceAllFunc(buf.Bytes(), func(m []byte) []byte {
		r, _ := strconv.ParseUint(string(astralToken.FindSubmatch(m)[1]), 16, 32)
		return utf8.AppendRune(nil, rune(r))
	}), nil
}

// yaml.v3 escapes every character outside the Basic Multilingual Plane (flag
// and other emoji) as \UXXXXXXXX in a double-quoted scalar. Clients decode
// that, but a person reading the config sees escapes instead of "🇭🇰 HK".
// Before encoding, such characters become a token of printable private-use
// characters; afterwards the tokens turn back into the characters.
const astralOpen, astralClose = "\uF8F0", "\uF8F1"

var astralToken = regexp.MustCompile(astralOpen + "([0-9a-f]{5,6})" + astralClose)

// protectAstral returns n with such characters replaced: a copy wherever
// something changed, as template scalars are shared between renders.
func protectAstral(n *yaml.Node) (*yaml.Node, bool) {
	out, changed := n, false
	if n.Kind == yaml.ScalarNode {
		var b strings.Builder
		for _, r := range n.Value {
			if r >= 0x10000 {
				b.WriteString(astralOpen + strconv.FormatInt(int64(r), 16) + astralClose)
				changed = true
				continue
			}
			b.WriteRune(r)
		}
		if changed {
			c := *n
			c.Value = b.String()
			out = &c
		}
	}
	var content []*yaml.Node
	for i, c := range n.Content {
		pc, ch := protectAstral(c)
		if ch && content == nil {
			content = append([]*yaml.Node(nil), n.Content...)
		}
		if ch {
			content[i] = pc
			changed = true
		}
	}
	if content != nil {
		if out == n {
			c := *n
			out = &c
		}
		out.Content = content
	}
	return out, changed
}

// fromYAMLNode converts a parsed YAML override into omaps / slices; scalars are
// kept as *yaml.Node so that their original representation survives.
func fromYAMLNode(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return fromYAMLNode(n.Content[0])
	case yaml.AliasNode:
		if n.Alias == nil {
			return nil, errors.New("dangling YAML alias")
		}
		return fromYAMLNode(n.Alias)
	case yaml.MappingNode:
		m := newMap()
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: only scalar keys are supported", k.Line)
			}
			if k.Value == "<<" {
				return nil, fmt.Errorf("line %d: YAML merge keys are not supported in overrides", k.Line)
			}
			v, err := fromYAMLNode(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m.set(k.Value, v)
		}
		return m, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := fromYAMLNode(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" {
			return nil, nil
		}
		return n, nil
	}
	return nil, fmt.Errorf("unsupported YAML node kind %d", n.Kind)
}

// ---------------------------------------------------------------------------
// JSON
// ---------------------------------------------------------------------------

func writeJSONString(b *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	b.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
	return nil
}

func writeJSON(b *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case *omap:
		b.WriteByte('{')
		for i, e := range t.kvs {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSONString(b, e.k); err != nil {
				return err
			}
			b.WriteByte(':')
			if err := writeJSON(b, e.v); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case map[string]any, map[any]any:
		return writeJSON(b, fromAny(t))
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case []string:
		items := make([]any, len(t))
		for i, s := range t {
			items[i] = s
		}
		return writeJSON(b, items)
	case []int:
		items := make([]any, len(t))
		for i, s := range t {
			items[i] = s
		}
		return writeJSON(b, items)
	case string:
		return writeJSONString(b, t)
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case int:
		b.WriteString(strconv.Itoa(t))
	case int64:
		b.WriteString(strconv.FormatInt(t, 10))
	case json.Number:
		b.WriteString(t.String())
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return errors.New("non-finite number")
		}
		b.WriteString(strconv.FormatFloat(t, 'g', -1, 64))
	default:
		var tmp bytes.Buffer
		enc := json.NewEncoder(&tmp)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(t); err != nil {
			return err
		}
		b.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
	}
	return nil
}

func encodeJSON(doc *omap) ([]byte, error) {
	var compact bytes.Buffer
	if err := writeJSON(&compact, doc); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// decodeJSONOrdered decodes one JSON value preserving object key order.
func decodeJSONOrdered(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := newMap()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, errors.New("invalid JSON object key")
				}
				v, err := decodeJSONOrdered(dec)
				if err != nil {
					return nil, err
				}
				m.set(k, v)
			}
			if _, err := dec.Token(); err != nil { // '}'
				return nil, err
			}
			return m, nil
		case '[':
			out := []any{}
			for dec.More() {
				v, err := decodeJSONOrdered(dec)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			if _, err := dec.Token(); err != nil { // ']'
				return nil, err
			}
			return out, nil
		}
		return nil, fmt.Errorf("unexpected delimiter %v", t)
	default:
		return t, nil // string, bool, json.Number or nil
	}
}

// ---------------------------------------------------------------------------
// Override
// ---------------------------------------------------------------------------

// parseOverride parses an override document; json selects the JSON syntax.
func parseOverride(data []byte, asJSON bool) (*omap, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var v any
	if asJSON {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var err error
		if v, err = decodeJSONOrdered(dec); err != nil {
			return nil, fmt.Errorf("override is not valid JSON: %w", err)
		}
		if _, err := dec.Token(); err != io.EOF {
			return nil, errors.New("override is not valid JSON: trailing data")
		}
	} else {
		var n yaml.Node
		if err := yaml.Unmarshal(data, &n); err != nil {
			return nil, fmt.Errorf("override is not valid YAML: %w", err)
		}
		var err error
		if v, err = fromYAMLNode(&n); err != nil {
			return nil, fmt.Errorf("override is not valid YAML: %w", err)
		}
	}
	if v == nil {
		return nil, nil
	}
	m, ok := v.(*omap)
	if !ok {
		return nil, errors.New("override must be a mapping at the top level")
	}
	return m, nil
}

// mergeInto deep-merges src into dst: maps merge, everything else replaces,
// null deletes the key.
func mergeInto(dst, src *omap) {
	for _, e := range src.kvs {
		if e.v == nil {
			dst.del(e.k)
			continue
		}
		if sm, ok := e.v.(*omap); ok {
			if cur, ok := dst.get(e.k); ok {
				if dm, ok := cur.(*omap); ok {
					mergeInto(dm, sm)
					continue
				}
			}
		}
		dst.set(e.k, stripNulls(e.v))
	}
}

func stripNulls(v any) any {
	switch t := v.(type) {
	case *omap:
		out := newMap()
		for _, e := range t.kvs {
			if e.v != nil {
				out.set(e.k, stripNulls(e.v))
			}
		}
		return out
	case []any:
		out := make([]any, 0, len(t))
		for _, e := range t {
			if e != nil {
				out = append(out, stripNulls(e))
			}
		}
		return out
	}
	return v
}
