package main

import (
	"context"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

type fakeBoot openwrt.BootInfo

func (f fakeBoot) BootInfo(context.Context) (openwrt.BootInfo, error) {
	return openwrt.BootInfo(f), nil
}

func TestShutdownHook(t *testing.T) {
	db := openConfigStore(t)
	epoch := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	device := fakeBoot{ID: "before", Started: epoch, Now: epoch.Add(time.Hour)}
	for range 2 {
		if err := recordShutdown(db, device); err != nil {
			t.Fatal(err)
		}
	}
	history, err := db.PowerHistory(t.Context(), "next-boot")
	if err != nil || len(history) != 1 || !history[0].Started.Equal(epoch) ||
		history[0].Stopped == nil || !history[0].Stopped.Equal(device.Now) {
		t.Fatalf("shutdown: %+v, %v", history, err)
	}
}
