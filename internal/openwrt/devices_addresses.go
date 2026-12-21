package openwrt

import (
	"net/netip"
	"slices"
	"strings"
)

type addressOwner struct {
	mac  string
	rank int
}

func (s deviceSnapshot) addresses(live map[string]*Device, blocked map[string]bool, allowed map[string]string) {
	// 地址漂移时优先使用可达邻居, 其次为活动租约, 最后是旧邻居.
	// 同等证据指向多台设备时跳过这个地址, 防止流量重复归属.
	owners := map[netip.Addr]addressOwner{}
	add := func(raw, mac string, rank int) bool {
		ip, _, _ := strings.Cut(raw, "/")
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.Zone() != "" {
			return false
		}
		addr = addr.Unmap()
		if !addr.IsGlobalUnicast() && !addr.IsLinkLocalUnicast() {
			return false
		}
		old := owners[addr]
		if old.rank < rank {
			owners[addr] = addressOwner{mac, rank}
		}
		if old.rank == rank && old.mac != mac {
			owners[addr] = addressOwner{"", rank}
		}
		return true
	}
	for line := range strings.Lines(s.Neighbors) {
		f := strings.Fields(line)
		i, j := slices.Index(f, "dev"), slices.Index(f, "lladdr")
		if i < 1 || j < 1 || i+1 >= len(f) || j+1 >= len(f) {
			continue
		}
		dev, mac := f[i+1], DeviceMAC(f[j+1])
		if allowed[dev] == "" || blocked[mac] {
			continue
		}
		switch f[len(f)-1] {
		case "REACHABLE":
			if add(f[0], mac, 3) && live[mac] == nil {
				live[mac] = &Device{MAC: mac, Connection: allowed[dev], Interface: dev, Addresses: []string{}}
			}
		case "STALE", "DELAY", "PROBE", "PERMANENT":
			add(f[0], mac, 1)
		}
	}
	// 主机提示和租约都可能回显人工名称. 只把独立识别到的名称作为历史记录的候选.
	for raw, name := range s.Hints {
		mac := DeviceMAC(raw)
		if d := live[mac]; d != nil && s.Settings[mac].automatic(name) {
			d.Hostname = name
		}
	}
	for _, l := range s.Leases {
		mac := DeviceMAC(l.MAC)
		if blocked[mac] {
			continue
		}
		if d := live[mac]; d != nil && d.Hostname == "" && s.Settings[mac].automatic(l.Name) {
			d.Hostname = l.Name
		}
		add(l.IP, mac, 2)
		for _, addr := range l.IPs {
			add(addr, mac, 2)
		}
	}
	for addr, owner := range owners {
		if d := live[owner.mac]; d != nil {
			d.Addresses = append(d.Addresses, addr.String())
		}
	}
}
