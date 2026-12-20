package openwrt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// 真实 ucode 读取临时 UCI 和网桥目录. 仅返回拟提交的 nft 文本, 便于逐项核对来源.
func TestAccessUCISources(t *testing.T) {
	binary, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	dir := t.TempDir()
	mkdir := func(name string) {
		if err := os.MkdirAll(dir+"/"+name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		if err := os.WriteFile(dir+"/"+name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"overlay", "delta", "net/br-lan/brif/lan1", "net/br-lan/brif/eth1", "net/br-lan/brif/phy0-ap0", "net/br-lan/brif/lan2", "net/lan2/phy80211"} {
		mkdir(name)
	}
	for _, device := range []string{"lan1", "lan2", "phy0-ap0", "eth1"} {
		mkdir("net/" + device)
		write("net/"+device+"/type", "1\n")
	}
	write("net/br-lan/address", "02:12:34:56:78:9a\n")
	write("capybara-access-input.nft", accessInput("80 443 8080"))
	net := `config interface 'lan'
    option device 'br-lan'
config device
    option type 'bridge'
    option name 'br-lan'
    list ports 'lan1'
    list ports 'lan2'
    list ports 'phy0-ap0'
    list ports 'eth1'
config interface 'wan'
    option device 'eth1'
`
	fw := `config zone
    option name 'lan'
    list network 'lan'
    option input 'REJECT'
config zone
    option name 'wan'
    list network 'wan'
`
	for i, target := range []string{"ACCEPT", "REJECT", "ACCEPT"} {
		name := fmt.Sprintf("cbw%08d", i)
		net += fmt.Sprintf("config interface '%s'\n option device 'br-%s'\n option ipaddr '192.168.24%d.1'\n", name, name, i)
		fw += fmt.Sprintf("config zone '%s'\n option name '%s'\nconfig rule '%s_admin'\n option src '%s'\n option target '%s'\n option family 'ipv4'\n option proto 'tcp'\n option dest_port '80 443 8080'\n", name, name, name, name, target)
		if i == 2 {
			fw += " option enabled '0'\n"
		}
	}
	write("network", net)
	write("firewall", fw)
	script, _, ok := strings.Cut(accessApplyCode, "function query(")
	if !ok {
		t.Fatal("missing query boundary")
	}
	script = `let fs = require("fs"), cfg = require("uci").cursor();` + wifiPolicyCode + accessRuleCode + script + `
    print(accessRules(lan,wired,wifi,management,null,inheritLAN,limits));
`
	cursor := fmt.Sprintf("cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay")
	isolate := strings.NewReplacer("cursor()", cursor, "/sys/class/net/", dir+"/net/", "/etc/config/", dir+"/", "/etc/", dir+"/")
	command := func(script, input string) *exec.Cmd {
		body := isolate.Replace(script)
		if strings.Contains(body, "/etc/") || strings.Contains(body, "fs.popen") || strings.Contains(body, "cursor()") {
			t.Fatal("expected isolated paths")
		}
		cmd := exec.CommandContext(t.Context(), binary, "-e", body)
		cmd.Stdin = bytes.NewBufferString(input)
		return cmd
	}
	run := func(script, input string) string {
		out, err := command(script, input).CombinedOutput()
		if err != nil {
			t.Fatalf("ucode: %v %s", err, out)
		}
		return string(out)
	}
	// 试运行遇到缺失的注册必须中止, 旧程序继续读取原配置.
	const preview = `{"ports":"80 443 8080","check":true}`
	if err := command(accessIncludeCode, preview).Run(); err == nil {
		t.Fatal("accepted missing registration during trial")
	}
	if data, err := os.ReadFile(dir + "/firewall"); err != nil || string(data) != fw {
		t.Fatal("trial wrote firewall configuration", err)
	}
	const req = `{"ports":"80 443 8080"}`
	if out := run(accessIncludeCode, req); !strings.Contains(out, "capybara_access_hook") {
		t.Fatal(out)
	}
	run(accessIncludeCode, preview)
	var result struct{ Added []string }
	if out := run(accessIncludeCode, req); json.Unmarshal([]byte(out), &result) != nil || result.Added == nil || len(result.Added) != 0 {
		t.Fatal(out)
	}
	batch := run(script, "")
	if !strings.Contains(batch, `device "lan1"`) || strings.Count(batch, "hook ingress") != 1 ||
		!strings.Contains(batch, "cb-wifi-br-cbw00000000") || strings.Count(batch, "cb-wifi-") != 1 ||
		strings.Contains(batch, "eth1") || strings.Contains(batch, "phy0-ap0") || strings.Contains(batch, "lan2") ||
		strings.Contains(batch, "cb-lan-inherit") {
		t.Fatalf("incorrect access list: %s", batch)
	}
	checkLAN := func(want bool) {
		t.Helper()
		got := run(script, "")
		if strings.Contains(got, `iifname "br-lan" return comment "cb-lan-inherit"`) != want ||
			strings.Contains(got, `iifname "br-lan" accept`) {
			t.Fatalf("LAN policy, want inherit=%t: %s", want, got)
		}
	}
	// WAN 的声明和实际桥成员均已移出后, 共享热点才交还 LAN 原有策略, 包括 REJECT.
	dedicated := strings.Replace(net, "    list ports 'eth1'\n", "", 1)
	write("network", dedicated)
	checkLAN(false)
	if err := os.Rename(dir+"/net/br-lan/brif/eth1", dir+"/detached"); err != nil {
		t.Fatal(err)
	}
	write("network", net)
	checkLAN(false)
	write("network", dedicated)
	checkLAN(true)
	write("firewall", fw+"config zone\n option name 'wan6'\n list device 'br-lan'\n")
	checkLAN(false)
	write("firewall", strings.Replace(fw, "name 'lan'", "name 'guest'", 1))
	checkLAN(false)
	write("firewall", strings.Replace(fw, "network 'wan'", "network 'lan'", 1))
	checkLAN(false)
	write("firewall", strings.ReplaceAll(fw, "ACCEPT", "REJECT"))
	checkLAN(true)
	if batch := run(script, ""); strings.Contains(batch, "cb-wifi-") {
		t.Fatal(batch)
	}
	testAccessUCIPorts(t, run)
}

// 用真实独立 WiFi 模板覆盖允许, 拒绝, 用户扩展和回滚期间外部编辑的场景.
func testAccessUCIPorts(t *testing.T, run func(string, string) string) {
	t.Helper()
	const cursor = `let cfg = require("uci").cursor();
for (let pkg in ["network","firewall"]) if (!cfg.load("/etc/config/" + pkg)) exit(1);
`
	run(cursor+wifiZoneSpec+`
for (let i = 0; i < 4; i++) {
    let name = sprintf("cbw1234567%d", i);
    let spec = sections(name, {gateway:"192.168.240.1",admin:i !== 1,ports:i === 1 ? "80 443" : "80 443 8080"});
    if (i === 2) spec.firewall[name + "_admin"][1].enabled = "0";
    if (i === 3) spec.network[name][1].device = "br-custom";
    for (let pkg in ["network","firewall"])
        for (let id, entry in spec[pkg]) {
            if (!cfg.set(pkg,id,entry[0])) exit(1);
            for (let key,value in entry[1]) if (!cfg.set(pkg,id,key,value)) exit(1);
        }
}
if (!cfg.commit("network") || !cfg.commit("firewall")) exit(1);
`, "")
	req := accessRequest{Ports: "80 443 9999"}
	apply := func() accessRegistration {
		input, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		out := run(accessIncludeCode, string(input))
		var result accessRegistration
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(out, err)
		}
		return result
	}
	reg := apply()
	if len(reg.Previous) != 2 || reg.Previous["cbw12345670"].Ports != "80 443 8080" || reg.Previous["cbw12345671"].Ports != "80 443" {
		t.Fatalf("unexpected changed rules: %+v", reg.Previous)
	}
	if next := apply(); len(next.Previous) != 0 || len(next.Added) != 0 {
		t.Fatal("not idempotent", next)
	}
	read := func() string {
		return run(cursor+`
for (let i = 0; i < 4; i++) {
    let s = cfg.get_all("firewall",sprintf("cbw1234567%d_admin",i));
    printf("%s %s\n",s.target,s.dest_port);
}`, "")
	}
	const custom = "ACCEPT 80 443 8080\nACCEPT 80 443 8080\n"
	if got := read(); got != "ACCEPT 80 443 9999\nREJECT 80 443 9999\n"+custom {
		t.Fatal(got)
	}
	run(cursor+`
if (!cfg.set("firewall","cbw12345670_admin","target","REJECT") || !cfg.commit("firewall")) exit(1);
`, "")
	req.Undo = &reg
	apply()
	if got := read(); got != "REJECT 80 443 9999\nREJECT 80 443\n"+custom {
		t.Fatal("rollback", got)
	}
}
