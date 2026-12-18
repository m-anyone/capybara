package server

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func (r *fakeRouter) RefreshDeviceLimits(context.Context) error {
	return r.failure
}

type pollingRouter struct {
	*fakeRouter
	count atomic.Int32
}

func (r *pollingRouter) RefreshDeviceLimits(context.Context) error {
	r.count.Add(1)
	return r.failure
}

func TestLimitRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &pollingRouter{fakeRouter: &fakeRouter{}}
		a := &api{router: r}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go a.RunDeviceLimits(ctx)
		synctest.Wait()
		if r.count.Load() != 1 {
			t.Fatal("missing startup refresh")
		}
		a.migration.Lock()
		time.Sleep(31 * time.Second)
		synctest.Wait()
		a.migration.Unlock()
		if r.count.Load() != 1 {
			t.Fatal("refresh during restore")
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if r.count.Load() != 2 {
			t.Fatal("missing retry")
		}
		cancel()
		synctest.Wait()
	})
}
