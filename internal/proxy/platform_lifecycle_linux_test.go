package proxy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 模拟冷启动, 续租, fw4 重建与重复停用. 只替换系统配置来源和文件位置,
// 服务在测试私有目录和独立网络命名空间中运行, 无需启动卡皮巴拉.
func TestPlatformLifecycle(t *testing.T) {
	core := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if core == "" {
		t.Skip("requires a verified local Mihomo package")
	}
	if relayDigest() == "" {
		t.Skip("make dnsrelay 后验证独立代理流量统计")
	}
	dir := t.TempDir()
	ip := testPlatformIP(t, dir)
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(core, filepath.Join(dir, "mihomo")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"run", "data", "changes"} {
		if err := directory(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := seedRules(filepath.Join(dir, "data")); err != nil {
		t.Fatal(err)
	}
	const target = "g0123456789abcdef"
	conf := Config{Relay: relayDigest(), Enabled: true, Version: recommended, Secret: "secret", Devices: []Device{
		{MAC: "02:00:00:00:00:01", Mode: "smart", Target: target},
	}, Groups: []Group{{ID: target, Name: "group", Strategy: "fallback"}}, Rules: Rules{UpdateTarget: target}}
	m := &Manager{root: dir}
	if err := m.ensureRelay(conf.Relay); err != nil {
		t.Fatal(err)
	}
	img, err := render(conf)
	if err != nil {
		t.Fatal(err)
	}
	write("config.json", img.Settings)
	write("template.json", img.Template)
	write("firewall", []byte(`config zone 'lan'
    option name 'lan'
    list network 'lan'

config zone 'wan'
    option name 'wan'
    list network 'wan'

config forwarding 'lan_wan'
    option src 'lan'
    option dest 'wan'
`))
	write("dhcp", []byte("config dnsmasq\n option domain 'test.lan'\n"))
	write("leases", []byte("0 02:00:00:00:00:01 192.168.1.101 dev *\n"))
	data := string(platformAssets()[0].content)
	edit := strings.NewReplacer(
		Root, dir, runDir, dir+"/run", "/sbin/ip", ip,
		"/tmp/dhcp.leases", dir+"/leases", "/etc/config/firewall", dir+"/firewall", "/etc/config/dhcp", dir+"/dhcp", "/etc/hosts", dir+"/hosts",
		"uci.cursor()", `uci.cursor("`+dir+`","`+dir+`/changes")`,
		`require("ubus").connect(null, 2)`, `{call:function() {return {interface:[
     {interface:"lan",device:"br-lan",proto:"static",up:true},
     {interface:"wan",device:"eth1",proto:"dhcp",up:true}
     ]};}}`)
	if !exists("/sys/module/nft_tproxy") {
		data = strings.ReplaceAll(data, "tproxy ' + family + ' to :19092", "counter")
	}
	write("network.uc", []byte(edit.Replace(data)))
	write("register.uc", []byte(edit.Replace(script("register.uc"))))
	platformNetTest(t, dir, `
check_rule_proxy() {
    ucode -e 'let cfg = json(require("fs").readfile("run/config.json")), rules = cfg["rule-providers"];
    for (let name in ["domain-cn", "ip-cn"]) if (rules[name].proxy != "rule-update") exit(1);
    let seen = 0;
    for (let group in cfg["proxy-groups"]) {
        if (group.name === "rule-update" && group.proxies[0] === "REJECT") seen++;
        if (group.name === "g0123456789abcdef" && group.proxies[0] === "DIRECT") seen++;
    }
    if (seen !== 2) exit(1);'
}
meter_epoch() {
    ucode -e 'print(json(require("fs").readfile("run/meter.json")).Epoch);'
}
check_meter() {
    test -s run/meter.ready
    test "$(cat run/meter.helper)" = "$(cat run/relay)"
    test ! -e run/meter.in
    test ! -e run/meter.out
    ucode -e 'let fs = require("fs");
    if (json(fs.readfile("run/meter.ready")).Template !== json(fs.readfile("config.json")).template) exit(1);
    if (json(fs.readfile("run/meter.json")).Stopped !== false) exit(1);'
    test "$(meter_epoch)" = "$epoch"
    nft list chain inet capybara_proxy_meter "cb_meter_$epoch" >/dev/null
    nft list map inet capybara_proxy_meter dispatch >/dev/null
}
check_stopped() {
    test ! -e run/meter.ready
    test ! -e run/meter.helper
    test ! -e run/dns.json
    test ! -e run/relay
    test "$(meter_epoch)" = "$epoch"
    ucode -e 'if (json(require("fs").readfile("run/meter.json")).Stopped !== true) exit(1);'
    if nft list tables inet | grep -q capybara_proxy; then exit 1; fi
}
ip link set lo up
nft add table inet fw4
nft add chain inet fw4 input
ucode - probe <register.uc
ucode - on <register.uc
ucode - check <register.uc
ucode network.uc start
epoch=$(meter_epoch)
check_meter
check_rule_proxy
grep -q 'test.lan' run/dns.json
grep -q '192.168.1.101' run/dns.json
nft list chain inet capybara_proxy select_device | grep -q 'fib daddr type local'
grep -q '192.168.1.101' run/config.json
./mihomo -d "$PWD/data" -f "$PWD/run/config.json" &
pid=$!
trap 'kill "$pid" 2>/dev/null || :' EXIT
sleep 1
echo "0 02:00:00:00:00:01 192.168.1.108 dev *" >leases
ucode network.uc watch
check_meter
grep -q '192.168.1.108' run/config.json
grep -q '192.168.1.108' run/dns.json
if grep -q '192.168.1.101' run/dns.json; then exit 3; fi
echo '192.168.1.9 nas.example.org' >hosts
ucode network.uc watch
grep -q nas.example.org run/dns.json
nft flush chain inet fw4 input
ucode network.uc event
ucode network.uc event
nft list chain inet fw4 input | grep -q cb-proxy-input-v1
ucode network.uc reload
check_meter
check_rule_proxy
# 策略路由临时占用统计位时, 代理仍沿用原分组. 冲突解除后监控自行恢复.
./ip -4 rule add pref 12091 fwmark 0x10000000/0x10000000 lookup 210
ucode network.uc event
test ! -e run/meter.ready
check_rule_proxy
./ip -4 rule del pref 12091
ucode network.uc watch
check_meter
# 整表被清空后重新计数, 正常停用和再次启动沿用这次的计数代.
nft delete table inet capybara_proxy_meter
ucode network.uc event
test "$(meter_epoch)" != "$epoch"
epoch=$(meter_epoch)
check_meter
ucode network.uc stop
check_stopped
ucode network.uc stop
check_stopped
ucode network.uc start
check_meter
ucode network.uc stop
check_stopped
ucode - off <register.uc
ucode - off <register.uc
if grep -q capybara_proxy firewall; then exit 1; fi
echo "config include 'capybara_proxy'" >>firewall
echo "    option path '/etc/example'" >>firewall
if ucode - on <register.uc; then exit 2; fi
grep -q /etc/example firewall
`)
}

func testPlatformIP(t *testing.T, dir string) string {
	t.Helper()
	ip := os.Getenv("CAPYBARA_TEST_IP")
	if ip == "" {
		ip = "/sbin/ip"
	}
	if exec.Command(ip, "-Version").Run() != nil {
		t.Skip("requires ip-full")
	}
	if err := os.Symlink(ip, filepath.Join(dir, "ip")); err != nil {
		t.Fatal(err)
	}
	return "./ip"
}
