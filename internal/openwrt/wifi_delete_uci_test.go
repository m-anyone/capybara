package openwrt

import (
	"os/exec"
	"testing"
)

// 同一个主接口在单频和双频之间切换. 过期的删除请求应在预检时结束,
// 只读取隔离目录中的配置, 保留热点及其独立网段.
func TestWiFiDeleteSnapshotUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	c := powerWiFiClient(t, "", "")
	if err := c.AddWiFi(ctx, dualTestInput()); err != nil {
		t.Fatal(err)
	}
	ref := powerWiFiRef(t, c)
	single, dual := []string{"radio0"}, []string{"radio0", "radio1"}
	reject := func(expected []string) {
		t.Helper()
		run, calls := c.run, 0
		c.run = func(cmd *exec.Cmd) error {
			calls++
			if calls != 1 || len(cmd.Args) != 3 || cmd.Args[2] != wifiWriteCode {
				t.Fatal("unexpected command after stale deletion")
			}
			return run(cmd)
		}
		err := c.DeleteWiFi(ctx, ref, expected)
		c.run = run
		if err != ErrWiFiConflict || calls != 1 {
			t.Fatalf("expected conflict during preflight, got %v, calls=%d", err, calls)
		}
		checkPendingWiFi(t, c, "")
	}
	if err := c.SetWiFiBands(ctx, ref, single); err != nil {
		t.Fatal(err)
	}
	reject(dual)
	if err := c.SetWiFiBands(ctx, ref, dual); err != nil {
		t.Fatal(err)
	}
	reject(single)
	reject([]string{"radio0", "radio2"})
	if powerWiFiRef(t, c) != ref {
		t.Fatal("primary interface changed")
	}
	// 重新确认相同的网卡集合即可删除, 网卡排列顺序由客户端决定.
	if err := c.DeleteWiFi(ctx, ref, []string{"radio1", "radio0"}); err != nil {
		t.Fatal(err)
	}
	checkPendingWiFi(t, c, "")
}
