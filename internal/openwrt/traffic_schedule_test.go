package openwrt

import (
	"testing"
	"testing/fstest"
)

func TestTrafficManaged(t *testing.T) {
	c := &Client{stat: nlbwStat(fstest.MapFS{})}
	if ok, err := c.trafficManaged(t.Context()); ok || err != nil {
		t.Fatal("optional package", ok, err)
	}
	for _, tc := range []struct {
		config        string
		managed, fail bool
	}{
		{`{"dir":"/etc/nlbwmon-data","interval":"2020-01-01/1","generations":"0"}`, true, false},
		{`{"dir":"/etc/nlbwmon-daily","interval":"2020-01-01/1","generations":"0"}`, true, false},
		{`{"dir":"/etc/nlbwmon-data","interval":"2020-01-01/1","generations":"10"}`, false, true},
		{`{"dir":"/etc/nlbwmon-data","interval":"1","generations":"0"}`, false, false},
		{`{"dir":"/mnt/custom","interval":"2020-01-01/1","generations":"0"}`, false, false},
		{"invalid", false, true},
	} {
		c := nlbwClient(t, tc.config, "/usr/bin/ucode", "-e", trafficScheduleCode)
		if ok, err := c.trafficManaged(t.Context()); ok != tc.managed || (err != nil) != tc.fail {
			t.Fatal(tc.config, ok, err)
		}
	}
}
