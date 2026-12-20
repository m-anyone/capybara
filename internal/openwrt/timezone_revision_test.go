package openwrt

import (
	"errors"
	"slices"
	"testing"
)

func TestTimezoneRevision(t *testing.T) {
	s, state, next := testZoneCron(t)
	ctx, c := t.Context(), s.client
	first, err := c.Timezones(ctx)
	if err != nil || !ValidRevision(first.Revision) {
		t.Fatal(first, err)
	}
	if err := c.SetTimezone(ctx, "", next.Name); !errors.Is(err, ErrInvalidTimezone) {
		t.Fatal("missing revision", err)
	}
	state.Rule = "CST-9"
	changed, err := c.Timezones(ctx)
	if err != nil || first.Revision == changed.Revision || first.Current != changed.Current {
		t.Fatal(changed, err)
	}
	if err := c.SetTimezone(ctx, first.Revision, next.Name); !errors.Is(err, ErrTimezoneChanged) || state.Rule != "CST-9" || len(s.changes) != 0 {
		t.Fatal("stale edit", err, state, s.changes)
	}
	for _, revision := range []string{changed.Revision, first.Revision} {
		if err := c.SetTimezone(ctx, revision, next.Name); err != nil || state.zoneSetting != next || !slices.Equal(s.changes, []string{"restart"}) {
			t.Fatal("confirmed or repeated edit", err, state, s.changes)
		}
	}
}

func TestTimezoneRevisionAfterRecovery(t *testing.T) {
	s, state, next := testZoneCron(t)
	ctx, c := t.Context(), s.client
	old := state.zoneSetting
	state.zoneSetting = next
	state.Zones["Europe/London"] = londonRule
	// 浏览器看到中断时的临时时区. 原操作恢复后应按新读到的状态比较.
	if err := c.saveTimezoneRecord(timezoneRecord{
		Change: &timezoneChange{Before: old, After: next}, Running: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	err := c.SetTimezone(ctx, Revision(next), "Europe/London")
	if !errors.Is(err, ErrTimezoneChanged) || state.zoneSetting != old || !slices.Equal(s.changes, []string{"restart"}) {
		t.Fatal(err, state, s.changes)
	}
	if record, err := c.timezoneRecord(); err != nil || record != nil {
		t.Fatal("unfinished recovery", err)
	}
}
