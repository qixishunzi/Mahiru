package geomatch

import (
	"net/netip"
	"os"
	"path/filepath"

	"github.com/xtls/xray-core/common/geodata"
	"google.golang.org/protobuf/proto"
)

// WriteTestData writes a small geosite.dat / geoip.dat into dir (tests).
func WriteTestData(dir string) error {
	sites := &geodata.GeoSiteList{Entry: []*geodata.GeoSite{
		{Code: "CN", Domain: []*geodata.Domain{{Type: geodata.Domain_Domain, Value: "baidu.com"}}},
		{Code: "OPENAI", Domain: []*geodata.Domain{
			{Type: geodata.Domain_Domain, Value: "openai.com"},
			{Type: geodata.Domain_Full, Value: "cdn.oaistatic.com"},
			{Type: geodata.Domain_Substr, Value: "chatgpt"},
			{Type: geodata.Domain_Regex, Value: `^sora\..*$`},
			{Type: geodata.Domain_Domain, Value: "openai.cn", Attribute: []*geodata.Domain_Attribute{{Key: "cn"}}},
		}},
	}}
	ips := &geodata.GeoIPList{Entry: []*geodata.GeoIP{
		{Code: "TELEGRAM", Cidr: []*geodata.CIDR{{Ip: []byte{149, 154, 160, 0}, Prefix: 20},
			{Ip: netip.MustParseAddr("2001:67c:4e8::").AsSlice(), Prefix: 48}}},
	}}
	for name, msg := range map[string]proto.Message{"geosite.dat": sites, "geoip.dat": ips} {
		b, err := proto.Marshal(msg)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
