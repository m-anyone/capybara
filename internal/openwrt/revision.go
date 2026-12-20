package openwrt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
)

var revisionPattern = regexp.MustCompile("^[0-9a-f]{32}$")

func ValidRevision(value string) bool {
	return revisionPattern.MatchString(value)
}

// Revision 为可公开的配置生成稳定版本. 只纳入与本次编辑有关的字段, 读写双方共用.
func Revision(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}
