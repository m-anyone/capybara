package openwrt

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"capybara/internal/store"
)

const (
	cronBegin = "# BEGIN capybara-reboot-v1"
	cronEnd   = "# END capybara-reboot-v1"
)

// 仅接管一行固定命令. 停用时将这行注释掉, 时间和星期仍可从系统读取.
var cronEntry = regexp.MustCompile(`^(# )?([0-9]{1,2})[ \t]+([0-9]{1,2})[ \t]+\*[ \t]+\*[ \t]+(\*|[0-6](,[0-6]){0,6})[ \t]+/sbin/reboot$`)

func parseCronEntry(line string) (store.RebootPlan, error) {
	m := cronEntry.FindStringSubmatch(line)
	if m == nil {
		return store.RebootPlan{}, ErrCronConflict
	}
	minute, _ := strconv.Atoi(m[2])
	hour, _ := strconv.Atoi(m[3])
	p := store.DefaultRebootPlan()
	p.Time, p.Enabled = fmt.Sprintf("%02d:%02d", hour, minute), m[1] == ""
	if m[4] != "*" {
		p.Days = nil
		for _, raw := range strings.Split(m[4], ",") {
			day, _ := strconv.Atoi(raw)
			if day == 0 {
				day = 7
			}
			p.Days = append(p.Days, day)
		}
		slices.Sort(p.Days)
	}
	if !p.Valid() {
		return store.RebootPlan{}, ErrCronConflict
	}
	return p, nil
}

// 使用路由器本地时间. BusyBox crond 的星期编号为 0 到 6, 周日对应 0.
func cronBlock(p store.RebootPlan) string {
	minute, _ := strconv.Atoi(p.Time[3:])
	hour, _ := strconv.Atoi(p.Time[:2])
	days := "*"
	if len(p.Days) != 7 {
		var values []string
		for _, day := range slices.Sorted(slices.Values(p.Days)) {
			values = append(values, strconv.Itoa(day%7))
		}
		days = strings.Join(values, ",")
	}
	prefix := ""
	if !p.Enabled {
		prefix = "# "
	}
	return fmt.Sprintf("%s\n%s%d %d * * %s /sbin/reboot\n%s\n", cronBegin, prefix, minute, hour, days, cronEnd)
}

type cronSection struct {
	plan       store.RebootPlan
	start, end int
}

func (s cronSection) present() bool { return s.end > 0 }

// 记录原文件的字节范围, 只替换完整且唯一的受管段. 边界损坏或段内出现其它任务时保留现场.
func parseCron(body string) (cronSection, error) {
	s := cronSection{plan: store.DefaultRebootPlan()}
	offset, step := 0, 0
	for raw := range strings.SplitAfterSeq(body, "\n") {
		line := strings.Trim(raw, " \t\r\n")
		switch {
		case step == 1:
			var err error
			s.plan, err = parseCronEntry(line)
			if err != nil {
				return cronSection{}, err
			}
			step = 2
		case step == 2:
			if line != cronEnd {
				return cronSection{}, ErrCronConflict
			}
			s.end, step = offset+len(raw), 0
		case line == cronBegin && !s.present():
			s.start, step = offset, 1
		case strings.HasPrefix(line, "# BEGIN capybara-reboot") || strings.HasPrefix(line, "# END capybara-reboot"):
			return cronSection{}, ErrCronConflict
		}
		offset += len(raw)
	}
	if step != 0 {
		return cronSection{}, ErrCronConflict
	}
	return s, nil
}

func (s cronSection) replace(body string, p store.RebootPlan) string {
	if s.present() {
		return body[:s.start] + cronBlock(p) + body[s.end:]
	}
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body + cronBlock(p)
}

// 新装路由器可能没有 root 任务表. 此时只接受卡皮巴拉生成的单个标准任务段.
func ValidManagedCrontab(data []byte) bool {
	body := string(data)
	section, err := parseCron(body)
	return err == nil && section.present() && body == cronBlock(section.plan)
}
