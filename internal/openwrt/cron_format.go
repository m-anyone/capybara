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
	cronBegin         = "# BEGIN capybara-reboot-v2"
	cronEnd           = "# END capybara-reboot-v2"
	legacyCronBegin   = "# BEGIN capybara-reboot-v1"
	legacyCronEnd     = "# END capybara-reboot-v1"
	legacyCronCommand = "/sbin/reboot"
)

// 解析时间字段后逐字核对对应版本的命令. 停用时用注释保留时间和星期.
var cronEntry = regexp.MustCompile(`^(# )?([0-9]{1,2})[ \t]+([0-9]{1,2})[ \t]+\*[ \t]+\*[ \t]+(\*|[0-6](,[0-6]){0,6})[ \t]+`)

func parseCronEntry(line, command string) (store.RebootPlan, error) {
	m := cronEntry.FindStringSubmatch(line)
	if m == nil || line[len(m[0]):] != command {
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
	return fmt.Sprintf("%s\n%s%d %d * * %s %s\n%s\n", cronBegin, prefix, minute, hour, days, scheduledCommand, cronEnd)
}

type cronSection struct {
	plan       store.RebootPlan
	start, end int
	legacy     bool
}

func (s cronSection) present() bool { return s.end > 0 }

// 记录原文件的字节范围, 只替换完整且唯一的受管段. 边界损坏或段内出现其它任务时保留现场.
func parseCron(body string) (cronSection, error) {
	s := cronSection{plan: store.DefaultRebootPlan()}
	command, end := scheduledCommand, cronEnd
	offset, step := 0, 0
	for raw := range strings.SplitAfterSeq(body, "\n") {
		line := strings.Trim(raw, " \t\r\n")
		switch {
		case step == 1:
			var err error
			s.plan, err = parseCronEntry(line, command)
			if err != nil {
				return cronSection{}, err
			}
			step = 2
		case step == 2:
			if line != end {
				return cronSection{}, ErrCronConflict
			}
			s.end, step = offset+len(raw), 0
		case (line == cronBegin || line == legacyCronBegin) && !s.present():
			if line == legacyCronBegin {
				s.legacy, command, end = true, legacyCronCommand, legacyCronEnd
			}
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

// 升级范围限定在已验证的完整旧任务段, 保留原时间、星期、制表符和启停标记.
func (s cronSection) upgrade(body string) string {
	if !s.legacy {
		return body
	}
	upgrade := strings.NewReplacer(legacyCronBegin, cronBegin, legacyCronEnd, cronEnd, legacyCronCommand, scheduledCommand)
	return body[:s.start] + upgrade.Replace(body[s.start:s.end]) + body[s.end:]
}

// UpgradeManagedCrontab 将旧备份中的受管计划转换为当前命令, 其它任务原样保留.
func UpgradeManagedCrontab(data []byte) ([]byte, error) {
	body := string(data)
	section, err := parseCron(body)
	if err != nil {
		return nil, err
	}
	if !section.legacy {
		return data, nil
	}
	return []byte(section.upgrade(body)), nil
}

// 新装路由器可能没有 root 任务表. 此时只接受卡皮巴拉生成的单个标准任务段.
func ValidManagedCrontab(data []byte) bool {
	body := string(data)
	section, err := parseCron(body)
	return err == nil && section.present() && section.upgrade(body) == cronBlock(section.plan)
}
