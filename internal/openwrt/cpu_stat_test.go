package openwrt

import (
	"math"
	"strings"
	"testing"
)

func TestParseCPUStat(t *testing.T) {
	const total = "cpu  100 20 30 200 40 10 5 1 70 12\n"
	const first = "cpu0 50 10 15 100 20 5 3 1 35 6\n"
	for _, tc := range []struct {
		name, lines string
		cores       int
	}{
		{"missing", "", 0},
		{"one core", first, 1},
		{"sparse IDs", first + "cpu12\t50 10 15 100 20 5 2 0 35 6\n", 2},
		{"stop at intr", first + "intr " + strings.Repeat("0 ", 1000) + "\ncpu1 1 2 3 4 5 6 7 8\n", 1},
		{"invalid ID", first + "cpuX 1 2 3 4 5 6 7 8\n", 0},
		{"duplicate", first + first, 0},
		{"missing counters", first + "cpu1 \n", 0},
		{"oversized line", first + "cpu1 " + strings.Repeat("1", 512), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseCPUStat(strings.NewReader(total + tc.lines))
			if !ok || got != (cpuTimes{busy: 166, idle: 240, cores: tc.cores}) {
				t.Fatalf("cpu stat: %+v, %v", got, ok)
			}
		})
	}
	if _, ok := parseCPUStat(strings.NewReader(first)); ok {
		t.Fatal("accepted per-core counters as aggregate")
	}
}

func TestParseCPUTimes(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		want       cpuTimes
		ok         bool
	}{
		{"all cores with guest time", "cpu  100 20 30 200 40 10 5 1 70 12\n", cpuTimes{busy: 166, idle: 240}, true},
		{"eight counters", "cpu\t1 2 3 4 5 6 7 8", cpuTimes{busy: 27, idle: 9}, true},
		{"missing", "", cpuTimes{}, false},
		{"single core", "cpu0 1 2 3 4 5 6 7 8", cpuTimes{}, false},
		{"too few counters", "cpu 1 2 3 4 5 6 7", cpuTimes{}, false},
		{"negative", "cpu 1 2 3 4 -5 6 7 8", cpuTimes{}, false},
		{"malformed", "cpu 1 2 3 4 5 6 7 ?", cpuTimes{}, false},
		{"counter overflow", "cpu 18446744073709551616 0 0 0 0 0 0 0", cpuTimes{}, false},
		{"sum overflow", "cpu 18446744073709551615 0 0 1 0 0 0 0", cpuTimes{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseCPUTimes(tc.line)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("cpu times: %+v, %v", got, ok)
			}
		})
	}
}

func TestCPUPercent(t *testing.T) {
	prev := cpuTimes{busy: 100, idle: 200}
	for _, tc := range []struct {
		name string
		curr cpuTimes
		want float64
	}{
		{"idle", cpuTimes{busy: 100, idle: 205}, 0},
		{"busy", cpuTimes{busy: 105, idle: 200}, 100},
		{"fraction", cpuTimes{busy: 101, idle: 207}, 12.5},
		{"large counter", cpuTimes{busy: math.MaxUint64 - 200, idle: 200}, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cpuPercent(prev, tc.curr)
			if got == nil || *got != tc.want {
				t.Fatalf("expected %v%% for %+v", tc.want, tc.curr)
			}
		})
	}
	for name, curr := range map[string]cpuTimes{
		"no ticks":      prev,
		"busy rollback": {busy: 99, idle: 210},
		"idle rollback": {busy: 110, idle: 199},
		"overflow":      {busy: math.MaxUint64, idle: 201},
	} {
		t.Run(name, func(t *testing.T) {
			if got := cpuPercent(prev, curr); got != nil {
				t.Fatalf("unexpected CPU usage %v%%", *got)
			}
		})
	}
}
