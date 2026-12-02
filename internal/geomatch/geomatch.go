// Package geomatch answers "is this domain in geosite:X / this address in
// geoip:Y" with the geo databases the panel keeps for its agents
// (geosite.dat, geoip.dat), using Xray's own loader and matchers, so the
// routing simulator decides exactly as the servers do.
package geomatch

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"

	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/common/platform"
)

// Matcher looks codes up in one directory's geosite.dat and geoip.dat.
type Matcher struct {
	dir   string
	mu    sync.Mutex
	sites map[string]geodata.DomainMatcher
	ips   map[string]geodata.IPMatcher
}

// New reads the databases in dir (they are opened on first use).
func New(dir string) *Matcher {
	return &Matcher{dir: dir, sites: map[string]geodata.DomainMatcher{}, ips: map[string]geodata.IPMatcher{}}
}

// Xray finds its databases through one process-wide location.
var locate sync.Once

func (m *Matcher) ready(file string) error {
	if _, err := os.Stat(filepath.Join(m.dir, file)); err != nil {
		return fmt.Errorf("%s is not on the panel yet", file)
	}
	locate.Do(func() { os.Setenv(platform.AssetLocation, m.dir) })
	return nil
}

// Site reports whether domain is in geosite:code.
func (m *Matcher) Site(code, domain string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt, ok := m.sites[code]
	if !ok {
		if err := m.ready("geosite.dat"); err != nil {
			return false, err
		}
		rules, err := geodata.ParseDomainRules([]string{"geosite:" + code}, geodata.Domain_Substr)
		if err != nil {
			return false, err
		}
		if mt, err = geodata.DomainReg.BuildDomainMatcher(rules); err != nil {
			return false, err
		}
		m.sites[code] = mt
	}
	return mt.MatchAny(domain), nil
}

// IP reports whether ip is in geoip:code.
func (m *Matcher) IP(code string, ip netip.Addr) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt, ok := m.ips[code]
	if !ok {
		if err := m.ready("geoip.dat"); err != nil {
			return false, err
		}
		rules, err := geodata.ParseIPRules([]string{"geoip:" + code})
		if err != nil {
			return false, err
		}
		if mt, err = geodata.IPReg.BuildIPMatcher(rules); err != nil {
			return false, err
		}
		m.ips[code] = mt
	}
	return mt.Match(net.IP(ip.Unmap().AsSlice())), nil
}
