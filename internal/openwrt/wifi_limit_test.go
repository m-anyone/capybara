package openwrt

import "testing"

func TestWiFiLimitValidation(t *testing.T) {
	for _, tc := range []struct {
		limit WiFiLimit
		valid bool
	}{
		{WiFiLimit{}, true}, {WiFiLimit{Upload: 1, Download: 10_000_000}, true},
		{WiFiLimit{Upload: 10_000_000}, true}, {WiFiLimit{Upload: -1}, false},
		{WiFiLimit{Download: -1}, false}, {WiFiLimit{Upload: 10_000_001}, false},
		{WiFiLimit{Download: 10_000_001}, false},
	} {
		input := dualTestInput()
		input.Limit = tc.limit
		update := WiFiUpdate{Access: &WiFiUpdateAccess{Limit: &tc.limit}}
		zone := wifiZone{Gateway: "192.168.240.1", Limit: tc.limit}
		if ValidWiFiLimit(tc.limit) != tc.valid || ValidWiFiInput(input) != tc.valid ||
			ValidWiFiUpdate(update) != tc.valid || validJournalZone(zone) != tc.valid {
			t.Fatalf("unexpected validation for %+v", tc.limit)
		}
	}
}

func TestWiFiLimitJournal(t *testing.T) {
	c, j, _ := editJournalFixture(t)
	j.Zone.Limit = WiFiLimit{Upload: 10_000_000, Download: 640}
	j.Edit.Target.Limit = WiFiLimit{Upload: 128}
	if safe := j.restricted().Limit; safe != (WiFiLimit{Upload: 128, Download: 640}) {
		t.Fatalf("unexpected transition: %+v", safe)
	}
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	got, err := c.pendingWiFiJournal(j.Name)
	if err != nil || got == nil || got.Zone != j.Zone || *got.Edit != *j.Edit {
		t.Fatalf("lost limit after restart: %+v, %v", got, err)
	}
	j.Edit.After, j.Edit.Target = j.Edit.Before, j.Zone
	j.Edit.Target.Limit = WiFiLimit{}
	if j.restricted() != j.Edit.Target {
		t.Fatal("expected one firewall commit when removing only a limit")
	}
}
