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
    print(accessRules(lan,wired,wifi,management));
`
	cursor := fmt.Sprintf("cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay")
	isolate := strings.NewReplacer("cursor()", cursor, "/sys/class/net/", dir+"/net/", "/etc/config/", dir+"/", "/etc/", dir+"/")
	run := func(script, input string) string {
		body := isolate.Replace(script)
		if strings.Contains(body, "/etc/") || strings.Contains(body, "fs.popen") || strings.Contains(body, "cursor()") {
			t.Fatal("expected isolated paths")
		}
		cmd := exec.CommandContext(t.Context(), binary, "-e", body)
		cmd.Stdin = bytes.NewBufferString(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("ucode: %v %s", err, out)
		}
		return string(out)
	}
	if out := run(accessIncludeCode, "false"); !strings.Contains(out, "capybara_access_hook") {
		t.Fatal(out)
	}
	var result struct{ Added []string }
	if out := run(accessIncludeCode, "false"); json.Unmarshal([]byte(out), &result) != nil || result.Added == nil || len(result.Added) != 0 {
		t.Fatal(out)
	}
	batch := run(script, "")
	if !strings.Contains(batch, `device "lan1"`) || strings.Count(batch, "hook ingress") != 1 ||
		!strings.Contains(batch, "cb-wifi-br-cbw00000000") || strings.Count(batch, "cb-wifi-") != 1 ||
		strings.Contains(batch, "eth1") || strings.Contains(batch, "phy0-ap0") || strings.Contains(batch, "lan2") {
		t.Fatalf("incorrect access list: %s", batch)
	}
	write("firewall", strings.ReplaceAll(fw, "ACCEPT", "REJECT"))
	if batch := run(script, ""); strings.Contains(batch, "cb-wifi-") {
		t.Fatal(batch)
	}
}
