package openwrt

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestReplaceImportTimezone(t *testing.T) {
	original := zoneSetting{"Asia/Shanghai", "CST-8"}
	imported := zoneSetting{"Europe/London", londonRule}
	for _, tc := range []struct {
		name            string
		current         zoneSetting
		active, pending bool
		wantErr         error
		reload          bool
	}{
		{"rollback", imported, true, false, nil, true},
		{"resume after commit", original, false, false, nil, true},
		{"restored", original, true, false, nil, false},
		{"pending", imported, true, true, errUnavailable, false},
		{"new name", zoneSetting{"UTC", "GMT0"}, true, false, ErrImportConflict, false},
		{"edited rule", zoneSetting{imported.Name, "GMT0"}, true, false, ErrImportConflict, false},
		{"original with edited rule", zoneSetting{original.Name, "CST-9"}, true, false, ErrImportConflict, false},
		{"legacy POSIX", zoneSetting{"", "CST-8"}, true, false, ErrImportConflict, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			c.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
			state := zoneState{zoneSetting: tc.current, Active: tc.active, Pending: tc.pending,
				Zones: map[string]string{original.Name: original.Rule, imported.Name: imported.Rule, "UTC": "GMT0"}}
			writes, reloads := 0, 0
			c.run = func(cmd *exec.Cmd) error {
				if cmd.Path == "/etc/init.d/system" && cmd.Args[1] == "reload" {
					state.Active = true
					reloads++
					return nil
				}
				switch cmd.Args[2] {
				case zoneReadCode:
					return json.NewEncoder(cmd.Stdout).Encode(state)
				case zoneImportWriteCode:
					var update [2]zoneSetting
					if json.NewDecoder(cmd.Stdin).Decode(&update) != nil || update != [2]zoneSetting{tc.current, original} {
						t.Fatalf("unexpected timezone change: %+v", update)
					}
					state.zoneSetting, state.Active = update[1], false
					writes++
					return nil
				}
				t.Fatal("unexpected command")
				return nil
			}
			err := c.changeTimezone(t.Context(), original.Name, timezoneWriteOptions{importZone: imported.Name, rollback: true})
			if !errors.Is(err, tc.wantErr) || (tc.reload && (writes != 1 || reloads != 1)) || (!tc.reload && (writes != 0 || reloads != 0)) {
				t.Fatalf("recovery: err=%v writes=%d reloads=%d", err, writes, reloads)
			}
		})
	}
}
