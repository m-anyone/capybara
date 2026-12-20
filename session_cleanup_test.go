package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSessionCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		stop := startSessionCleanup(t.Context(), func(ctx context.Context) error {
			if calls.Add(1) == 1 {
				return errors.New("busy")
			}
			return nil
		})
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatal("missing startup cleanup")
		}
		time.Sleep(sessionCleanupInterval)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatal("missing cleanup retry")
		}
		stop()
		time.Sleep(sessionCleanupInterval)
		if calls.Load() != 2 {
			t.Fatal("cleanup after stop")
		}
	})
}
