package openwrt

import (
	"reflect"
	"strings"
	"testing"

	"capybara/internal/store"
)

func TestCronDays(t *testing.T) {
	// 穷举每天和所有非空星期组合, 特别覆盖周日 0 与界面 7 的转换.
	for mask := 1; mask < 128; mask++ {
		p := store.RebootPlan{Time: "00:09"}
		for day := 1; day <= 7; day++ {
			if mask&(1<<(day-1)) != 0 {
				p.Days = append(p.Days, day)
			}
		}
		for _, enabled := range []bool{true, false} {
			p.Enabled = enabled
			got, err := parseCron(cronBlock(p))
			if err != nil || !got.present() || !reflect.DeepEqual(got.plan, p) {
				t.Fatalf("plan %+v, got %+v, err=%v", p, got.plan, err)
			}
		}
	}
	p := store.RebootPlan{Enabled: true, Time: "01:08", Days: []int{7, 1}}
	if got := cronBlock(p); got != cronBegin+"\n8 1 * * 1,0 "+scheduledCommand+"\n"+cronEnd+"\n" {
		t.Fatal("unexpected Sunday task", got)
	}
	p = store.DefaultRebootPlan()
	if got := cronBlock(p); got != cronBegin+"\n# 0 4 * * * "+scheduledCommand+"\n"+cronEnd+"\n" {
		t.Fatal("unexpected default task", got)
	}
}

func TestCronManagedSection(t *testing.T) {
	p := store.DefaultRebootPlan()
	p.Enabled = true
	block := cronBlock(p)
	for _, bad := range []string{
		block + block, cronBegin, cronEnd, strings.TrimSuffix(block, cronEnd+"\n"),
		strings.ReplaceAll(block, "/sbin/reboot", "/sbin/reboot now"),
		strings.ReplaceAll(block, cronEnd, "extra\n"+cronEnd),
		strings.ReplaceAll(block, "v2", "v3"),
		strings.ReplaceAll(block, "0 4", "60 4"),
		strings.ReplaceAll(block, "0 4", "0 24"),
		strings.ReplaceAll(block, "* * *", "* * 0,0"),
		strings.ReplaceAll(block, "* * *", "* * 7"),
		strings.ReplaceAll(block, "* * *", "* 8 *"),
	} {
		if _, err := parseCron(bad); err != ErrCronConflict {
			t.Fatalf("accepted malformed block: %s", bad)
		}
	}
	const before = "# local task\r\n8 2 * * * /sbin/reboot\r\n\n"
	const after = "15 0 * * 2 /usr/bin/other"
	input := before + block + after
	section, err := parseCron(input)
	if err != nil || !reflect.DeepEqual(section.plan, p) {
		t.Fatal(section.plan, err)
	}
	p.Enabled = false
	if out := section.replace(input, p); out != before+cronBlock(p)+after {
		t.Fatal("changed other tasks")
	}
}
