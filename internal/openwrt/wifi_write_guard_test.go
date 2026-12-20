package openwrt

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// 无需 OpenWrt 即可验证预检的范围和返回值. 损坏的记录只阻止关联写入,
// 仍有其他热点在等待时优先通知后台继续重试.
func TestWiFiWriteGuardScope(t *testing.T) {
	c, j, path := editJournalFixture(t)
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	const broken = "cbwffffffff"
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), broken+".json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "Home"}
	for _, tc := range []struct {
		affected []string
		want     error
	}{
		{nil, nil},
		{[]string{broken}, errUnavailable},
		{[]string{"cbw00000000"}, errResponse},
		{[]string{j.Name}, ErrWiFiEditPending},
		{[]string{j.Name, broken}, ErrWiFiEditPending},
		{[]string{broken, j.Name}, ErrWiFiEditPending},
	} {
		reads := 0
		c.run = func(cmd *exec.Cmd) error {
			switch cmd.Args[2] {
			case wifiWriteCode:
				var change wifiChange
				if json.NewDecoder(cmd.Stdin).Decode(&change) != nil || !slices.Equal(change.Guarded, []string{j.Name, broken}) {
					t.Fatalf("unexpected guarded networks: %v", change.Guarded)
				}
				return json.NewEncoder(cmd.Stdout).Encode(map[string]any{"state": "same", "recover": tc.affected})
			case wifiEditStateCode:
				reads++
				return errUnavailable
			default:
				t.Fatal("unexpected write during recovery")
				return nil
			}
		}
		wantReads := 0
		if slices.Contains(tc.affected, j.Name) {
			wantReads = 1
		}
		err := c.SetWiFiEnabled(t.Context(), ref, false)
		if !errors.Is(err, tc.want) || reads != wantReads {
			t.Fatalf("affected=%v, got %v, reads=%d", tc.affected, err, reads)
		}
	}
}
