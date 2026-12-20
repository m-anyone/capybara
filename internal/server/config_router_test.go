package server

import (
	"context"
	"slices"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 模拟路由器在写锁内核对实际值, 支持重复恢复和外部修改.
func (r *fakeRouter) ReplaceImportHostname(ctx context.Context, expected, next string) error {
	status, err := r.Status(ctx)
	if err != nil || status.Hostname == next {
		return err
	}
	if status.Hostname != expected {
		return openwrt.ErrImportConflict
	}
	return r.SetHostname(ctx, openwrt.HostnameState{Hostname: expected, Configured: expected}, next)
}

func (r *fakeRouter) ReplaceImportTimezone(ctx context.Context, expected, next string, rollback bool) error {
	zones, err := r.Timezones(ctx)
	if err != nil || zones.Current == next {
		return err
	}
	if zones.Current != expected {
		return openwrt.ErrImportConflict
	}
	return r.SetTimezone(ctx, next)
}

func (r *fakeRouter) ReplaceImportHosts(ctx context.Context, expected, next []openwrt.Host) error {
	hosts, err := r.Hosts(ctx)
	if err != nil || slices.Equal(hosts, next) {
		return err
	}
	if !slices.Equal(hosts, expected) {
		return openwrt.ErrImportConflict
	}
	return r.SetHosts(ctx, openwrt.HostsRevision(hosts), next)
}

func (r *fakeRouter) ReplaceImportRebootPlan(ctx context.Context, expected, next store.RebootPlan, rollback bool) error {
	plan, err := r.RebootPlan(ctx)
	if err != nil || plan.Equal(next) {
		return err
	}
	if !plan.Equal(expected) {
		return openwrt.ErrImportConflict
	}
	return r.SetRebootPlan(ctx, next)
}
