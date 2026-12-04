package geomatch

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// Entry is one site of a geosite list.
type Entry struct {
	Type  string // full | suffix | keyword | regex
	Value string
}

// Domain types in geosite.dat (common/geodata Domain_Type).
var siteTypes = map[uint64]string{0: "keyword", 1: "regex", 2: "suffix", 3: "full"}

// lists caches decoded lists by file, code and the file's time.
var lists = struct {
	sync.Mutex
	m map[string]listEntry
}{m: map[string]listEntry{}}

type listEntry struct {
	at    time.Time
	sites []Entry
	ips   []netip.Prefix
}

// maxCached is how many lists stay decoded (rule lists are served to clients).
const maxCached = 64

// SiteList returns the entries of geosite:code ("code@attr" keeps the
// entries carrying that attribute).
func (m *Matcher) SiteList(code string) ([]Entry, error) {
	e, err := m.list("geosite.dat", code)
	return e.sites, err
}

// IPList returns the ranges of geoip:code.
func (m *Matcher) IPList(code string) ([]netip.Prefix, error) {
	e, err := m.list("geoip.dat", code)
	return e.ips, err
}

// ErrNoCode is returned for a code the database does not have.
var ErrNoCode = errors.New("no such code")

func (m *Matcher) list(file, code string) (listEntry, error) {
	path := filepath.Join(m.dir, file)
	st, err := os.Stat(path)
	if err != nil {
		return listEntry{}, fmt.Errorf("%s is not on the panel yet", file)
	}
	code = strings.ToLower(strings.TrimSpace(code))
	key := file + "|" + code
	lists.Lock()
	if e, ok := lists.m[key]; ok && e.at.Equal(st.ModTime()) {
		lists.Unlock()
		return e, nil
	}
	lists.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil {
		return listEntry{}, err
	}
	name, attr, _ := strings.Cut(code, "@")
	e := listEntry{at: st.ModTime()}
	found := false
	err = eachEntry(raw, func(entry []byte) (bool, error) {
		cc, err := countryCode(entry)
		if err != nil || !strings.EqualFold(cc, name) {
			return true, err
		}
		found = true
		if file == "geosite.dat" {
			e.sites, err = decodeSites(entry, attr)
		} else {
			e.ips, err = decodeIPs(entry)
		}
		return false, err
	})
	if err != nil {
		return listEntry{}, fmt.Errorf("%s: %w", file, err)
	}
	if !found {
		return listEntry{}, ErrNoCode
	}
	lists.Lock()
	if len(lists.m) >= maxCached {
		for k := range lists.m { // drop one at random
			delete(lists.m, k)
			break
		}
	}
	lists.m[key] = e
	lists.Unlock()
	return e, nil
}

// eachEntry calls fn with each entry (field 1) of a GeoSiteList / GeoIPList
// until fn returns false.
func eachEntry(b []byte, fn func([]byte) (bool, error)) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		if num == 1 && typ == protowire.BytesType {
			v, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			b = b[n:]
			more, err := fn(v)
			if err != nil || !more {
				return err
			}
			continue
		}
		n = protowire.ConsumeFieldValue(num, typ, b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
	}
	return nil
}

// fields calls fn for each field of a message.
func fields(b []byte, fn func(num protowire.Number, typ protowire.Type, v []byte, x uint64)) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		switch typ {
		case protowire.BytesType:
			v, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			fn(num, typ, v, 0)
			b = b[n:]
		case protowire.VarintType:
			x, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			fn(num, typ, nil, x)
			b = b[n:]
		default:
			n := protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			b = b[n:]
		}
	}
	return nil
}

func countryCode(entry []byte) (string, error) {
	// country_code is field 1 and comes first; read just that
	num, typ, n := protowire.ConsumeTag(entry)
	if n < 0 {
		return "", protowire.ParseError(n)
	}
	if num != 1 || typ != protowire.BytesType {
		cc := ""
		err := fields(entry, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) {
			if num == 1 && typ == protowire.BytesType {
				cc = string(v)
			}
		})
		return cc, err
	}
	v, m := protowire.ConsumeBytes(entry[n:])
	if m < 0 {
		return "", protowire.ParseError(m)
	}
	return string(v), nil
}

// decodeSites reads GeoSite.domain (field 2): Domain{type 1, value 2, attribute 3{key 1}}.
func decodeSites(entry []byte, attr string) ([]Entry, error) {
	var out []Entry
	var derr error
	err := fields(entry, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) {
		if num != 2 || typ != protowire.BytesType {
			return
		}
		var t uint64
		var val string
		hasAttr := attr == ""
		if err := fields(v, func(num protowire.Number, typ protowire.Type, v []byte, x uint64) {
			switch {
			case num == 1 && typ == protowire.VarintType:
				t = x
			case num == 2 && typ == protowire.BytesType:
				val = string(v)
			case num == 3 && typ == protowire.BytesType && !hasAttr:
				_ = fields(v, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) {
					if num == 1 && typ == protowire.BytesType && strings.EqualFold(string(v), attr) {
						hasAttr = true
					}
				})
			}
		}); err != nil {
			derr = err
			return
		}
		if st, ok := siteTypes[t]; ok && val != "" && hasAttr {
			out = append(out, Entry{Type: st, Value: val})
		}
	})
	if err == nil {
		err = derr
	}
	return out, err
}

// decodeIPs reads GeoIP.cidr (field 2): CIDR{ip 1, prefix 2}; reverse_match
// (field 3) lists are refused (a client list cannot say "everything but").
func decodeIPs(entry []byte) ([]netip.Prefix, error) {
	var out []netip.Prefix
	reverse := false
	err := fields(entry, func(num protowire.Number, typ protowire.Type, v []byte, x uint64) {
		switch {
		case num == 3 && typ == protowire.VarintType:
			reverse = x != 0
		case num == 2 && typ == protowire.BytesType:
			var ip []byte
			var bits uint64
			_ = fields(v, func(num protowire.Number, typ protowire.Type, v []byte, x uint64) {
				if num == 1 && typ == protowire.BytesType {
					ip = v
				} else if num == 2 && typ == protowire.VarintType {
					bits = x
				}
			})
			if a, ok := netip.AddrFromSlice(ip); ok {
				if p, err := a.Unmap().Prefix(int(bits)); err == nil {
					out = append(out, p)
				}
			}
		}
	})
	if err == nil && reverse {
		err = errors.New("reverse-match lists are not supported")
	}
	return out, err
}
