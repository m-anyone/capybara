package firmware

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 在临时目录模拟 OpenWrt 加载平台函数的顺序, 仅借助空函数记录操作.
// 所有磁盘检查和写入都用测试函数替代, 验证原生写入失败和扩容失败的不同处理.
func TestRamdiskResize(t *testing.T) {
	for _, tc := range []struct{ state, want string }{
		{"unrelated", "write "}, {"repartition", "write "}, {"write-fail", "write "},
		{"mounted", "write check "}, {"mismatch", "write check verify "},
		{"ok", "write check verify grow sync "},
		{"resize-fail", "write check verify grow check restore verify "},
		{"remount", "write check verify grow check "},
	} {
		t.Run(tc.state, func(t *testing.T) {
			dir := t.TempDir()
			script := strings.Replace(resizeScript, ". /lib/upgrade/platform.sh", ". ./platform.sh", 1)
			for name, text := range map[string]string{"resize.sh": script, "platform.sh": `
platform_do_upgrade() { printf 'write '; [ "$state" != write-fail ]; }
`} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("/bin/sh", "-c", `
state=$1
cb_image=fixture
cb_dev=fixture
cb_blocks=31
IMAGE=fixture
UPGRADE_OPT_SAVE_PARTITIONS=1
[ "$state" != unrelated ] || IMAGE=other
[ "$state" != repartition ] || UPGRADE_OPT_SAVE_PARTITIONS=0
. ./platform.sh
. ./resize.sh
v(){ :; }
checked=0
cb_offline(){
	printf 'check '
	checked=$((checked+1))
	[ "$state" != mounted ] && { [ "$state" != remount ] || [ "$checked" = 1 ]; }
}
cb_matches_image(){ printf 'verify '; [ "$state" != mismatch ]; }
cb_resize(){ printf 'grow '; [ "$state" = ok ]; }
get_image_dd(){ printf 'restore '; }
sync(){ printf 'sync '; }
platform_do_upgrade "$IMAGE" || :
`, "run", tc.state)
			cmd.Dir = dir
			if output, err := cmd.CombinedOutput(); err != nil || string(output) != tc.want {
				t.Fatalf("%q: %v", output, err)
			}
		})
	}
}
