package openwrt

import (
	"bufio"
	"bytes"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

type cpuTimes struct {
	busy, idle uint64
	cores      int
}

func readCPUTimes() (cpuTimes, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	defer f.Close()
	return parseCPUStat(f)
}

func parseCPUStat(r io.Reader) (cpuTimes, bool) {
	lines := bufio.NewReaderSize(r, 512)
	line, err := lines.ReadSlice('\n')
	if err != nil && err != io.EOF {
		return cpuTimes{}, false
	}
	times, ok := parseCPUTimes(string(line))
	if ok {
		times.cores = onlineCPUs(lines)
	}
	return times, ok
}

func onlineCPUs(lines *bufio.Reader) int {
	// 在线 CPU 编号可能跳号, 按汇总行之后的 cpuN 行数统计. 在较长的 intr 行前停止.
	var last uint64
	for count := 0; ; count++ {
		prefix, err := lines.Peek(3)
		if err != nil && err != io.EOF {
			return 0
		}
		if string(prefix) != "cpu" {
			return count
		}
		line, err := lines.ReadSlice('\n')
		end := bytes.IndexAny(line, " \t")
		if (err != nil && err != io.EOF) || end <= 3 || len(bytes.TrimSpace(line[end:])) == 0 {
			return 0
		}
		id, err := strconv.ParseUint(string(line[3:end]), 10, 32)
		if err != nil || count > 0 && id <= last {
			return 0
		}
		last = id
	}
}

func parseCPUTimes(line string) (cpuTimes, bool) {
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return cpuTimes{}, false
	}
	// 前八项已包含 guest 和 guest_nice 的时间, 其中 idle 和 iowait 计为空闲.
	var total, idle uint64
	for i, field := range fields[1:9] {
		ticks, err := strconv.ParseUint(field, 10, 64)
		if err != nil || ticks > math.MaxUint64-total {
			return cpuTimes{}, false
		}
		total += ticks
		if i == 3 || i == 4 {
			idle += ticks
		}
	}
	return cpuTimes{busy: total - idle, idle: idle}, true
}

func cpuPercent(prev, curr cpuTimes) *float64 {
	if curr.busy < prev.busy || curr.idle < prev.idle || curr.busy > math.MaxUint64-curr.idle {
		return nil
	}
	busy, idle := curr.busy-prev.busy, curr.idle-prev.idle
	if busy+idle == 0 {
		return nil
	}
	percent := float64(busy) / float64(busy+idle) * 100
	return &percent
}
