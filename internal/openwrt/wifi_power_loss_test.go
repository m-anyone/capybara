package openwrt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 真实 UCI 仅操作临时目录. 在指定的提交点结束子进程, 完整跳过 Go 的错误回滚.
// 用相同目录重新创建客户端模拟开机, netifd、fw4、dnsmasq 和射频由测试接管.
func TestWiFiPowerLoss(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	if root := os.Getenv("CAPYBARA_TEST_WIFI_ROOT"); root != "" {
		c := powerWiFiClient(t, root, os.Getenv("CAPYBARA_TEST_WIFI_CUT"))
		switch os.Getenv("CAPYBARA_TEST_WIFI_ACTION") {
		case "add":
			t.Fatal(c.AddWiFi(t.Context(), dualTestInput()))
		case "delete":
			t.Fatal(c.DeleteWiFi(t.Context(), powerWiFiRef(t, c)))
		case "edit":
			t.Fatal(editPowerWiFi(t, c))
		case "expand":
			t.Fatal(expandPowerWiFi(t, c))
		case "limit":
			t.Fatal(limitPowerWiFi(t, c))
		case "disable":
			t.Fatal(c.SetWiFiEnabled(t.Context(), WiFiRef{ID: "iot", Radio: "radio0", SSID: "IoT"}, false))
		case "block", "unblock":
			block := os.Getenv("CAPYBARA_TEST_WIFI_ACTION") == "block"
			_, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: blockMAC, Note: blockNote}, !block, block)
			t.Fatal(err)
		case "recover":
			c.RecoverWiFi(t.Context())
		}
		t.Fatal("test process survived the interruption")
	}
	for _, action := range []string{"add", "delete"} {
		for _, at := range []string{"before-wireless", "wireless", "network", "dhcp", "firewall"} {
			t.Run(action+"/"+at, func(t *testing.T) {
				c := powerWiFiClient(t, "", "")
				if action == "delete" {
					if err := c.AddWiFi(t.Context(), dualTestInput()); err != nil {
						t.Fatal(err)
					}
					checkPendingWiFi(t, c, "")
				}
				cutWiFiProcess(t, c.wifiRoot, action, at)
				j := checkPendingWiFi(t, c, action)
				// 新增写完网段但未写入无线时, 再在自动清理中途断电一次.
				if action == "add" && at == "before-wireless" {
					cutWiFiProcess(t, c.wifiRoot, "recover", "network")
					checkPendingWiFi(t, c, action)
				}
				keep := action == "add" && at == "wireless" || action == "delete" && at == "before-wireless"
				for attempt := range 2 {
					boot := powerWiFiClient(t, c.wifiRoot, "")
					// 无线接口已提交后断电, 新增保留网段, 删除回收网段.
					// 启动重载再失败一次, 由同一进程重新核对正式 UCI 并完成恢复.
					if attempt == 0 && at == "wireless" {
						run := boot.run
						boot.run = func(cmd *exec.Cmd) error {
							if cmd.Path == "/sbin/wifi" {
								return errUnavailable
							}
							return run(cmd)
						}
						if boot.RecoverWiFi(t.Context()) != WiFiRetry {
							t.Fatal("missing background retry")
						}
						checkPendingWiFi(t, boot, action)
						boot.run = run
						if boot.RetryWiFi(t.Context()) != WiFiRecovered {
							t.Fatal("failed to resume after boot")
						}
					} else if boot.RecoverWiFi(t.Context()) != WiFiRecovered {
						t.Fatal("startup recovery failed")
					}
					checkPendingWiFi(t, boot, "")
					for _, pkg := range []string{"network", "dhcp", "firewall", "wireless"} {
						data, err := os.ReadFile(filepath.Join(c.wifiRoot, "etc/config", pkg))
						if err != nil || bytes.Contains(data, []byte(j.Name)) != keep || !bytes.Contains(data, []byte("lan")) {
							t.Fatalf("unexpected %s contents after %s/%s: %v", pkg, action, at, err)
						}
					}
					if keep {
						powerWiFiRef(t, boot)
					}
				}
			})
		}
	}
}

func dualTestInput() WiFiInput {
	input := exampleWiFi()
	input.Secondary = "radio1"
	return input
}

// 写进度失败时应在第一笔 UCI 提交前退出. 恢复权限后同一个请求可以直接重试.
func TestWiFiJournalBeforeWritesUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c := powerWiFiClient(t, "", "")
	dir, err := c.wifiJournalDir(true)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"add", "delete"} {
		change := func() error {
			if action == "add" {
				return c.AddWiFi(t.Context(), dualTestInput())
			}
			return c.DeleteWiFi(t.Context(), powerWiFiRef(t, c))
		}
		before := make(map[string][]byte)
		for _, pkg := range []string{"network", "dhcp", "firewall", "wireless"} {
			path := filepath.Join(c.wifiRoot, "etc/config", pkg)
			before[path], err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := change(); !errors.Is(err, errUnavailable) {
			t.Fatalf("unexpected %s error: %v", action, err)
		}
		for path, original := range before {
			if data, err := os.ReadFile(path); err != nil || !bytes.Equal(original, data) {
				t.Fatalf("changed %s before saving progress", filepath.Base(path))
			}
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Fatal(err)
		}
		checkPendingWiFi(t, c, "")
	}
}

func powerWiFiRef(t *testing.T, c *Client) WiFiRef {
	t.Helper()
	ap := powerWiFiAP(t, c)
	return testWiFiRef(ap)
}

func powerWiFiAP(t *testing.T, c *Client) WiFiNetwork {
	t.Helper()
	var networks []WiFiNetwork
	if err := c.runUCIScript(t.Context(), wifiCursor+`printf("%J",networks);`, nil, &networks); err != nil {
		t.Fatal(err)
	}
	for _, ap := range networks {
		if ap.SSID == dualTestInput().SSID && ap.Secondary != "" && ap.Gateway != "" {
			return ap
		}
	}
	t.Fatal("missing dual-band AP")
	return WiFiNetwork{}
}

func checkPendingWiFi(t *testing.T, c *Client, action string) wifiJournal {
	t.Helper()
	pending, err := c.wifiJournals()
	if err != nil {
		t.Fatal(err)
	}
	if action == "" && len(pending) == 0 {
		return wifiJournal{}
	}
	if len(pending) != 1 || pending[0].Action != action {
		t.Fatalf("unexpected WiFi journal, want %q, got %+v", action, pending)
	}
	return pending[0]
}

func cutWiFiProcess(t *testing.T, root, action, at string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWiFiPowerLoss$")
	cmd.Env = append(os.Environ(), "TMPDIR="+root, "CAPYBARA_TEST_WIFI_ROOT="+root, "CAPYBARA_TEST_WIFI_CUT="+at, "CAPYBARA_TEST_WIFI_ACTION="+action)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected interrupted %s/%s: %v %s", action, at, err, out)
	}
}

func powerWiFiClient(t *testing.T, root, cut string) *Client {
	t.Helper()
	z := new(testZones)
	c := z.fake(t)
	c.managementPorts = managementPorts(8080)
	if root == "" {
		root = c.wifiRoot
		for _, sub := range []string{"delta", "overlay"} {
			if err := os.Mkdir(filepath.Join(root, sub), 0700); err != nil {
				t.Fatal(err)
			}
		}
		for pkg, data := range map[string]string{
			"wireless": testRadios,
			"network":  "config interface 'lan'\n option device 'br-lan'\n",
			"dhcp":     "config dhcp 'lan'\n option interface 'lan'\n",
			"firewall": "config zone 'lan'\n option name 'lan'\n list network 'lan'\nconfig zone 'wan'\n option name 'wan'\n list network 'wan'\n",
		} {
			if err := os.WriteFile(filepath.Join(root, "etc/config", pkg), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	c.wifiRoot = root
	replace := strings.NewReplacer("/etc/config/", root+"/etc/config/", "/sys/class/net/", root+"/net/",
		"uci.cursor()", fmt.Sprintf("uci.cursor(%q,%q,%q)", root+"/etc/config", root+"/delta", root+"/overlay"))
	mock := c.run
	reloaded, verified := false, false
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" {
			if cut == "reload" {
				t.Fatal(syscall.Kill(os.Getpid(), syscall.SIGKILL))
			}
			reloaded = true
			return nil
		}
		if cmd.Path != "/usr/bin/ucode" {
			target := cmd.Args[len(cmd.Args)-1]
			if cmd.Path == "/usr/sbin/nft" && (target == "forward" || target == "capybara_wire") {
				// 模拟的运行规则来自临时 UCI 已提交的策略, 包括编辑时的过渡策略.
				pending, err := c.wifiJournals()
				// 无线写入可能在预检中触发之前的网段恢复. 仅网段记录持有防火墙策略.
				pending = slices.DeleteFunc(pending, func(j wifiJournal) bool { return j.Reload != nil })
				if err != nil || len(pending) != 1 {
					t.Fatalf("expected a pending WiFi operation: %v", err)
				}
				z.name = pending[0].Name
				probe, err := c.zoneScript(t.Context(), zoneChange{Name: z.name, Probe: true})
				if err != nil || target == "forward" && probe.Existing == nil {
					t.Fatalf("failed to read temporary firewall rules: %v", err)
				}
				z.zone = probe.Existing
			}
			return mock(cmd)
		}
		if cmd.Args[2] == wifiReloadStatusCode && cut == "reload" {
			_, err := fmt.Fprint(cmd.Stdout, `"stale"`)
			return err
		}
		if cmd.Args[2] == wifiEditRuntimeCode {
			if cut == "before-verify" || cut == "grant" {
				if !reloaded {
					t.Fatal("verified wireless before reload")
				}
				if cut == "before-verify" {
					t.Fatal(syscall.Kill(os.Getpid(), syscall.SIGKILL))
				}
			}
			verified = true
			_, err := fmt.Fprint(cmd.Stdout, "true")
			return err
		}
		body := replace.Replace(cmd.Args[2])
		if strings.Contains(body, `"/etc/`) || strings.Contains(body, "uci.cursor()") || strings.Contains(body, `"/sys/`) {
			t.Fatal("unisolated UCI script")
		}
		const wifi = `if (!cfg.commit("wireless")) exit(1);`
		const zone = `if (!cfg.commit(pkg)) exit(1);`
		switch cut {
		case "before-wireless":
			body = strings.Replace(body, wifi, "exit(72);", 1)
		case "wireless":
			body = strings.Replace(body, wifi, wifi+" exit(72);", 1)
		case "network", "dhcp", "firewall":
			body = strings.Replace(body, zone, fmt.Sprintf("{ %s if (pkg === %q) exit(72); }", zone, cut), 1)
		case "grant":
			if verified {
				body = strings.Replace(body, zone, `{ `+zone+` if (pkg === "firewall") exit(72); }`, 1)
			}
		}
		cmd.Args[2] = body
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 72 && cut != "" {
			t.Fatal(syscall.Kill(os.Getpid(), syscall.SIGKILL))
		}
		if err != nil {
			t.Fatalf("ucode execution failed: %v %s", err, stderr.String())
		}
		return nil
	}
	return c
}
