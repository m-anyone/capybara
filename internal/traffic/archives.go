package traffic

import (
	"math"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const (
	ready        = "ready"
	loading      = "loading"
	incomplete   = "incomplete"
	retainedDays = 30
	lifetime     = 4
)

// 统计窗口的最大日龄, 当天为 0. 按归档的日期而非本地经过的小时数划分窗口.
var lastAge = [...]int{0, 2, 6, retainedDays - 1, math.MaxInt}

func cycleStart(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour).In(now.Location())
}

type archiveDay struct {
	name string
	age  int
}

type total struct {
	bytes    openwrt.Traffic
	overflow bool
}

type archives struct {
	cycle                        string
	expires, nextTry             time.Time
	listed, listFailed, retrying bool
	archiveFailed                bool
	archiveCount                 int
	archived                     map[string]store.TrafficCounts
	resets                       map[string]store.TrafficReset
	totals                       map[string]*[5]total
	queue, failed                []archiveDay
}

func resetAge(start time.Time, reset store.TrafficReset) int {
	if reset.At == 0 {
		return math.MaxInt
	}
	// 重置时记录的原始文件日期在切换时区后仍有效. 旧版重置记录沿用 UTC 周期.
	if date, err := time.Parse(time.DateOnly, reset.Day); err == nil {
		return ageOf(start, date)
	}
	return int((start.Unix() - reset.At/86400*86400) / 86400)
}

func ageOf(start, date time.Time) int {
	today := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	return int(today.Sub(date) / (24 * time.Hour))
}

func delta(row openwrt.Traffic, base store.TrafficReset) openwrt.Traffic {
	// 分方向扣除重置前的流量, 设备暂时缺失或计数回退时下限为零.
	row.Upload -= min(row.Upload, base.Upload)
	row.Download -= min(row.Download, base.Download)
	return row
}

func orderedDays(start time.Time, days []string) []archiveDay {
	var queue []archiveDay
	for _, name := range days {
		date, err := time.Parse(time.DateOnly, name)
		if age := ageOf(start, date); err == nil && age > 0 {
			queue = append(queue, archiveDay{name, age})
		}
	}
	slices.SortFunc(queue, func(a, b archiveDay) int { return a.age - b.age })
	return slices.Compact(queue)
}

func (t *total) add(row openwrt.Traffic) {
	if row.Upload > math.MaxUint64-t.bytes.Upload || row.Download > math.MaxUint64-t.bytes.Download {
		t.overflow = true
		return
	}
	t.bytes.Upload += row.Upload
	t.bytes.Download += row.Download
}

// 归档可能含有其他设备重置前的计数. 只在对应设备的基准日减一次, 更早的日期直接跳过.
func (a *archives) merge(start time.Time, age int, rows map[string]openwrt.Traffic) {
	for mac, row := range rows {
		reset := a.resets[mac]
		limit := resetAge(start, reset)
		if age > limit {
			continue
		}
		if age == limit {
			row = delta(row, reset)
		}
		sums := a.totals[mac]
		if sums == nil {
			sums = new([5]total)
			a.totals[mac] = sums
		}
		for i := 1; i < len(lastAge); i++ {
			if age <= lastAge[i] {
				sums[i].add(row)
			}
		}
	}
}

// 队列从近到远排列. 一旦读完某个窗口就可显示, 最早需要重试的日期决定哪些窗口受损.
func (a *archives) fill(r *Report, maxAge int) {
	for i := 1; i < len(lastAge); i++ {
		limit := min(lastAge[i], maxAge)
		pending := len(a.queue) > 0 && a.queue[0].age <= limit
		switch {
		case i == lifetime && a.archiveFailed && maxAge >= retainedDays:
			r.States[i] = incomplete
		case a.listFailed || (len(a.failed) > 0 && a.failed[0].age <= limit) || (pending && a.retrying):
			r.States[i] = incomplete
		case !a.listed || pending:
			r.States[i] = loading
		default:
			var sum total
			if row := a.totals[r.MAC]; row != nil {
				sum = row[i]
			}
			if i == lifetime && maxAge >= retainedDays {
				old := a.archived[r.MAC]
				sum.add(openwrt.Traffic{Upload: old.Upload, Download: old.Download})
			}
			sum.add(r.Totals[0])
			if sum.overflow {
				r.States[i] = incomplete
				continue
			}
			r.Totals[i], r.States[i] = sum.bytes, ready
		}
	}
}
