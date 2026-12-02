package database

import (
	"regexp"

	"gorm.io/gorm"
)

// byteUnits rewrites the binary units the panel wrote into ledger notes
// ("100 GiB") as the panel writes them now ("100 GB"). Only a number followed
// by a unit changes, in notes the panel generated (分配套餐 / 流量额度).
var oldUnit = regexp.MustCompile(`(\d) ([KMGTP])iB\b`)

func byteUnits(tx *gorm.DB) error {
	return rewrite(tx, "traffic_ledgers", "note", func(s string) (string, bool) {
		if !oldUnit.MatchString(s) {
			return s, false
		}
		return oldUnit.ReplaceAllString(s, "$1 ${2}B"), true
	})
}
