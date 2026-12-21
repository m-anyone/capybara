package openwrt

import (
	"os/exec"
	"slices"
	"testing"
)

func TestSaveTrafficForUpgrade(t *testing.T) {
	const commit = nlbwPath + " -c commit"
	for _, tc := range []struct {
		state        string
		commit, fail bool
	}{
		{"missing", false, false}, {"disabled", false, false}, {"stopped", false, false},
		{"no socket", false, false}, {"custom", false, false}, {"volatile", false, false},
		{"mismatch", false, false}, {"monthly", false, false}, {"unknown", false, false},
		{"active", true, false}, {"daily", true, false},
		{"failed", true, true}, {"restarted", true, true},
	} {
		t.Run(tc.state, func(t *testing.T) {
			f := fakeNLBW{t: t, files: nlbwFiles(), interval: testInterval, dir: testDirectory}
			f.installed()
			switch tc.state {
			case "missing":
				delete(f.files, "usr/sbin/nlbw")
			case "disabled":
				f.disabled = true
			case "no socket":
				delete(f.files, "var/run/nlbwmon.sock")
			case "custom":
				f.dir = "/etc/custom"
			case "daily":
				f.dir = "/etc/nlbwmon-daily"
			case "monthly":
				f.interval = "1"
			case "failed":
				f.fail = commit
			case "unknown":
				f.fail = "status"
			}
			c := f.client()
			switch tc.state {
			case "stopped":
				f.active = nil
			case "mismatch":
				f.active.Dir = "/etc/custom"
			case "restarted":
				c.run = func(cmd *exec.Cmd) error {
					if cmd.Path == nlbwPath {
						f.active.PID++
					}
					return f.run(cmd)
				}
			}
			err := c.saveTrafficForUpgrade(t.Context(), func(string) bool { return tc.state != "volatile" })
			if (err != nil) != tc.fail || slices.Contains(f.calls, commit) != tc.commit {
				t.Fatal(f.calls, err)
			}
			if tc.commit && !tc.fail && !slices.Equal(f.calls, []string{"status", nlbwService + " enabled", commit, "status"}) {
				t.Fatal(f.calls)
			}
		})
	}
}
