package openwrt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

const MaxHosts = 256

var (
	ErrInvalidHosts = errors.New("openwrt: invalid host records")
	ErrHostConflict = errors.New("openwrt: host record conflict")
	ErrHostsChanged = errors.New("openwrt: host records changed")
	ErrHostsPending = errors.New("openwrt: pending DHCP changes")
)

type Host struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
}

var hostRevision = regexp.MustCompile("^[0-9a-f]{32}$")

func ValidHostsRevision(revision string) bool {
	return hostRevision.MatchString(revision)
}

// 版本只取决于 UCI 中托管的记录及顺序. 页面和写锁内的检查使用同一份计算规则.
func HostsRevision(hosts []Host) string {
	if hosts == nil {
		hosts = []Host{}
	}
	data, _ := json.Marshal(hosts)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

func validHostName(name string) bool {
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		if !ValidHostname(label) {
			return false
		}
	}
	// 末段至少包含一个非数字字符, 避免把 IPv4 地址当成域名.
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

func NormalizeHosts(hosts []Host) ([]Host, error) {
	if hosts == nil || len(hosts) > MaxHosts {
		return nil, ErrInvalidHosts
	}
	// 同名允许各一条 A 和 AAAA 记录, 比较时忽略大小写和尾点.
	type key struct {
		name string
		ipv4 bool
	}
	seen := make(map[key]bool, len(hosts))
	out := make([]Host, len(hosts))
	for i, host := range hosts {
		name := strings.TrimSuffix(host.Name, ".")
		ip, err := netip.ParseAddr(host.IP)
		if !validHostName(name) || err != nil || ip.Zone() != "" || ip.Is4In6() {
			return nil, ErrInvalidHosts
		}
		name = strings.ToLower(name)
		k := key{name, ip.Is4()}
		if seen[k] {
			return nil, ErrInvalidHosts
		}
		seen[k] = true
		out[i] = Host{Name: name, IP: ip.String()}
	}
	return out, nil
}
