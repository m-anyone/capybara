package server

import (
	"context"
	"slices"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 模拟路由器在写锁内核对实际值, 支持重复恢复和外部修改.
func (r *fakeRouter) ReplaceImportHostname(ctx context.Context, expected, next openwrt.HostnameState, rollback bool) error {
	current, err := r.Hostname(ctx)
	if err != nil || current == next {
		return err
	}
	if current != expected {
		return openwrt.ErrImportConflict
	}
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.hostname, r.configuredHostname = next.Hostname, nil
	if next.Configured != next.Hostname {
		r.configuredHostname = &next.Configured
	}
	return nil
}

func (r *fakeRouter) ReplaceImportTimezone(ctx context.Context, expected, next string, rollback bool) error {
	zones, err := r.Timezones(ctx)
	if err != nil || zones.Current == next {
		return err
	}
	if zones.Current != expected {
		return openwrt.ErrImportConflict
	}
	return r.SetTimezone(ctx, zones.Revision, next)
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
	return r.SetRebootPlan(ctx, expected, next)
}
