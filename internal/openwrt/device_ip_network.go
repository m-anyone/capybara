package openwrt

import (
	"context"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type deviceIPNetwork struct {
	Device, Gateway string
	Mask            int
	Members         []string
}

type deviceIPSnapshot struct {
	Pending            bool
	Networks           []deviceIPNetwork
	Gateways, Attached []string
	Leases             []deviceLease
	Neighbors          string
}

// 调用方持有 DHCP 写锁. 查询和提交均重新采样, 以便设备切换 WiFi 后按新网段校验.
func (c *Client) deviceIPNetworks(ctx context.Context, mac, ip string) ([]DeviceIPSubnet, error) {
	mac = DeviceMAC(mac)
	if mac == "" || !ValidDeviceIP(ip) {
		return nil, ErrInvalidDeviceIP
	}
	var snap deviceIPSnapshot
	if err := c.runUCIScript(ctx, deviceIPNetworkCode, map[string]string{"mac": mac, "ip": ip}, &snap); err != nil {
		return nil, err
	}
	if snap.Pending {
		return nil, ErrHostsPending
	}
	if snap.Networks == nil || snap.Leases == nil {
		return nil, errResponse
	}
	return snap.subnets(os.DirFS(filepath.Join(c.wifiRoot, "/sys/class/net")), mac, ip)
}

const (
	oldNeighbor = iota + 1
	activeLease
	wiredPort
	liveNeighbor
	wirelessPort
)

func deviceIPNeighbors(neighbors, mac, ip string, note func(string, int)) bool {
	conflict := false
	for line := range strings.Lines(neighbors) {
		fields := strings.Fields(line)
		i, j := slices.Index(fields, "dev"), slices.Index(fields, "lladdr")
		if i < 1 || i+1 >= len(fields) || j < 1 || j+1 >= len(fields) {
			continue
		}
		owner := DeviceMAC(fields[j+1])
		if owner == "" {
			continue
		}
		var strength int
		switch fields[len(fields)-1] {
		case "REACHABLE", "PERMANENT":
			strength = liveNeighbor
		case "STALE", "DELAY", "PROBE":
			strength = oldNeighbor
		default:
			continue
		}
		if owner == mac {
			note(fields[i+1], strength)
		} else if fields[0] == ip {
			conflict = true
		}
	}
	return conflict
}

// 无线关联可能早于获取地址, 切换后旧网段的邻居和租约还会保留一段时间.
// 按来源强度筛选网段. 没有任何定位信息时允许用户从所有 DHCP 内网选择.
func (s deviceIPSnapshot) subnets(sys fs.FS, mac, ip string) ([]DeviceIPSubnet, error) {
	rank, best := map[string]int{}, 0
	note := func(dev string, value int) {
		rank[dev] = max(rank[dev], value)
		best = max(best, value)
	}
	for _, dev := range s.Attached {
		note(dev, wirelessPort)
	}
	conflict := deviceIPNeighbors(s.Neighbors, mac, ip, note)
	leases := []netip.Addr{}
	for _, lease := range s.Leases {
		if DeviceMAC(lease.MAC) == mac {
			if a, err := netip.ParseAddr(lease.IP); err == nil {
				leases = append(leases, a)
			}
		} else if lease.IP == ip {
			conflict = true
		}
	}
	prefixes := make([]netip.Prefix, len(s.Networks))
	for i, n := range s.Networks {
		gw, err := netip.ParseAddr(n.Gateway)
		if err != nil || !gw.Is4() || !ValidDeviceIP(n.Gateway) || n.Mask < 1 || n.Mask > 30 ||
			!limitInterface.MatchString(n.Device) {
			continue
		}
		prefix := netip.PrefixFrom(gw, n.Mask).Masked()
		if gw == prefix.Addr() || !prefix.Contains(gw.Next()) {
			continue
		}
		prefixes[i] = prefix
		if slices.ContainsFunc(leases, prefix.Contains) {
			note(n.Device, activeLease)
		}
		if len(n.Members) > 0 && best < liveNeighbor {
			bridgeEntries(sys, n.Device, n.Members, func(raw, _ string) {
				if raw == mac {
					note(n.Device, wiredPort)
				}
			})
		}
	}
	target, _ := netip.ParseAddr(ip)
	allowed, reserved := false, slices.Contains(s.Gateways, ip)
	subnets := []DeviceIPSubnet{}
	for i, n := range s.Networks {
		prefix := prefixes[i]
		if !prefix.IsValid() || rank[n.Device] != best {
			continue
		}
		subnets = append(subnets, DeviceIPSubnet{CIDR: prefix.String(), Gateway: n.Gateway})
		if prefix.Contains(target) {
			// 按实际掩码排除网络地址与广播地址, 保留动态地址池外的可用地址.
			allowed = true
			reserved = reserved || n.Gateway == ip || target == prefix.Addr() || !prefix.Contains(target.Next())
		}
	}
	slices.SortFunc(subnets, func(a, b DeviceIPSubnet) int { return strings.Compare(a.Gateway, b.Gateway) })
	subnets = slices.Compact(subnets)
	if ip != "" {
		if !allowed || reserved {
			return subnets, ErrDeviceIPSubnet
		}
		if conflict {
			return subnets, ErrDeviceIPConflict
		}
	}
	return subnets, nil
}
