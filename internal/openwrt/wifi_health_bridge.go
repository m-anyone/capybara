package openwrt

import "net/netip"

// 复用列表的分组和版本计算, 在读取运行信息前核对所选热点. 仅返回接口状态和地址.
const wifiHealthTargetCode = wifiCursor + wifiRevisionCode + `
let target = json(fs.stdin.read("all"));
let ap = filter(networks, n => n.id === target.id)[0];
let current = !!ap && apRevision(ap) === target.revision;
`

const wifiHealthConfirmCode = wifiHealthTargetCode + `printf("%J", current);`

const wifiHealthCode = wifiHealthTargetCode + wifiClientsCode + `
if (!current) { print('{"conflict":true}'); exit(0); }
let group = groups[ap.id], name = network(group[0]) || "";
if (ap.disabled) { printf("%J", {ap}); exit(0); }
let wireless = wirelessData(), sample = sampleNetwork(ap, wireless);
// 对当前关联的终端核对同一 /24 内的有效租约. MAC 和设备名留在路由器内.
function leaseCount() {
    if (!ap.connected || !ap.gateway) return null;
    let leases = wireless.bus.call("luci-rpc", "getDHCPLeases", {})?.dhcp_leases;
    if (type(leases) !== "array") return null;
    let leased = {}, prefix = substr(ap.gateway, 0, rindex(ap.gateway, ".") + 1);
    for (let l in leases) {
        let mac = lc(l.macaddr || "");
        if (sample.seen[mac] && l.expires !== 0 && index(l.ipaddr || "", prefix) === 0)
            leased[mac] = true;
    }
    return length(leased);
}
function networkStatus() {
    if (!wireless.bus || !match(name, /^[a-zA-Z0-9_]+$/)) return null;
    let net = wireless.bus.call("network.interface." + name, "status", {});
    if (!net) return null;
    let device = net.l3_device || net.device;
    let link = {up:net.up, pending:net.pending, device, addresses:net["ipv4-address"]};
    if (!device || !net.up) return link;
    let info = wireless.bus.call("network.device", "status", {name:device});
    let members = info?.["bridge-members"];
    if (type(members) === "array") {
        // 同一网桥上可能还有其它在线热点. 按当前无线接口逐个核对归属.
        let attached = true;
        for (let section in group) {
            let iface = apInterface(wireless.status, section);
            if (!iface?.ifname) attached = null;
            else if (index(members, iface.ifname) < 0) { attached = false; break; }
        }
        link.attached = attached;
    }
    return link;
}
let link = null, leases = null;
try { link = networkStatus(); } catch (e) {}
try { leases = leaseCount(); } catch (e) {}
printf("%J", {ap, name, runtime:sample.reports, link, leases});
`

type wifiHealthSample struct {
	Conflict bool
	AP       WiFiNetwork
	Name     string
	Runtime  map[string]wifiBandSample
	Link     *wifiHealthLink
	Leases   *int
}

type wifiHealthLink struct {
	Up        *bool
	Pending   bool
	Device    string
	Attached  *bool
	Addresses []struct {
		Address string
		Mask    int
	}
}

// 只有 netifd 已绑定的本地私网 IPv4 可用于后续 DNS 查询和公网探测.
func (s wifiHealthSample) checkBridge() (WiFiHealthCheck, string) {
	link := s.Link
	managed := wifiManagedName.MatchString(s.Name)
	fail := func(detail string) (WiFiHealthCheck, string) {
		return healthCheck("bridge", "fail", detail), ""
	}
	switch {
	case s.Name == "":
		return healthCheck("bridge", "unknown", "请在 LuCI 中核对热点绑定的网络."), ""
	case managed && s.AP.Gateway == "":
		return fail("独立网段缺少网关或区域配置, 请在 LuCI 中核对接口.")
	case link == nil || link.Up == nil:
		return healthCheck("bridge", "unknown", "暂时无法读取网络接口, 请检查 netifd 的运行状态."), ""
	case link.Pending:
		return healthCheck("bridge", "unknown", "网络接口正在启动, 请稍后重新检查."), ""
	case !*link.Up:
		return fail("网络接口已停止, 请检查接口的启动状态.")
	case managed && link.Device != "br-"+s.Name:
		return fail("热点使用的网桥与独立网段不一致, 请检查接口绑定.")
	}
	var gateway string
	for _, address := range link.Addresses {
		if managed && (address.Address != s.AP.Gateway || address.Mask != 24) {
			continue
		}
		if ip, err := netip.ParseAddr(address.Address); err == nil && ip.Is4() && ip.IsPrivate() {
			gateway = ip.String()
			break
		}
	}
	if gateway == "" {
		if managed {
			return fail("网桥缺少预期的 IPv4 网关或 /24 掩码, 请核对接口地址.")
		}
		return healthCheck("bridge", "unknown", "此网络的网关由系统管理, 请核对终端获得的地址."), ""
	}
	if link.Attached == nil {
		return healthCheck("bridge", "unknown", "网关为 "+gateway+", 暂时无法确认无线接口与网桥的绑定."), gateway
	}
	if !*link.Attached {
		return fail("有无线接口未接入对应网桥, 请核对此热点绑定的网络.")
	}
	return healthCheck("bridge", "pass", "无线接口已接入网桥, 本机 IPv4 地址为 "+gateway+"."), gateway
}
