package openwrt

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAccessSSHKernel(t *testing.T) {
	// 子进程在隔离的回环口上模拟 SSH 和其它服务, 检查实际 TCP 握手.
	if mode := os.Getenv("CAPYBARA_TEST_SSH_PROBE"); mode != "" {
		probe := func(port string, allow bool) {
			t.Helper()
			addr := "127.0.0.1:" + port
			l, err := net.Listen("tcp4", addr)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			c, err := net.DialTimeout("tcp4", addr, 300*time.Millisecond)
			if err == nil {
				c.Close()
			}
			if (err == nil) != allow {
				t.Fatalf("%s: port %s, allow=%t: %v", mode, port, allow, err)
			}
		}
		probe("22", mode != "closed")
		probe("2222", mode == "open")
		probe("2323", false)
		probe("2424", true)
		return
	}

	allow := accessRuleBatch(t, `"br-lan", [], ["br-cbw12345678"], [80,443,8080]`, true)
	deny := accessRuleBatch(t, `"br-lan", [], [], [80,443,8080]`, true)
	ssh := func(bridge string, installed bool) string {
		cmd := exec.CommandContext(t.Context(), "ucode", "-")
		cmd.Stdin = strings.NewReader(accessRuleCode + fmt.Sprintf(`print(sshRules({%q:[{port:22},{port:2222,ip:"127.0.0.1"}]},%t));`, bridge, installed))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("ucode: %v %s", err, out)
		}
		return string(out)
	}
	// 由 kernelWiFiRules 统一在 CLONE_NEWNET 内执行 nft. 模拟系统放行 22 和 2424, 拦截 2222 和 2323.
	const input = `add chain inet fw4 input { type filter hook input priority 0; policy accept; }
add rule inet fw4 input ct state established accept
add rule inet fw4 input tcp dport { 2222, 2323 } drop
`
	// 先用原网桥名验证 nft 回读格式及入口早于 ct state, 再用回环口测试连接.
	const read = "nft -n list chain inet fw4 input"
	start := input + allow + ssh("br-cbw12345678", false)
	// 模拟 fw4 清空规则后再次安装, 包括内核中仍保留空链的情况.
	restart := "nft -f - <<'NFT'\nflush table inet fw4\n" + start + "NFT\n"
	if got := kernelWiFiRules(t, start, restart+read); !sshEntryMatches(got) {
		t.Fatal(got)
	}
	lo := strings.NewReplacer("br-cbw12345678", "lo", "br-cbw*", "lo")
	probe := func(mode string) string {
		return fmt.Sprintf("CAPYBARA_TEST_SSH_PROBE=%s /proc/%d/exe -test.run='^TestAccessSSHKernel$'\n", mode, os.Getpid())
	}
	reload := func(batch string) string { return "nft -f - <<'NFT'\n" + lo.Replace(batch) + "NFT\n" }
	// 热点权限撤回后更换受管网桥, 原接口恢复系统策略.
	result := kernelWiFiRules(t, lo.Replace(start),
		"ip link set lo up\n"+probe("open")+
			reload(deny+ssh("br-cbw12345678", true))+probe("closed")+
			reload(deny+ssh("br-cbw87654321", true))+probe("other")+read)
	if strings.Count(result, "jump capybara_ssh") != 1 {
		t.Fatal(result)
	}
}
