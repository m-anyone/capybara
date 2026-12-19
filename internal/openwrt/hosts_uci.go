package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"time"
)

var dhcpWrites = make(chan struct{}, 1)

type hostsUpdate struct {
	Previous []Host `json:"previous"`
	Next     []Host `json:"next"`
}

func (c *Client) Hosts(ctx context.Context) ([]Host, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var data statusBuffer
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", hostsReadCode)
	cmd.Stdout = &data
	if c.runUCICommand(ctx, cmd) != nil {
		return nil, errUnavailable
	}
	var hosts []Host
	if json.Unmarshal(data, &hosts) != nil {
		return nil, errResponse
	}
	if _, err := NormalizeHosts(hosts); err != nil {
		return nil, errResponse
	}
	return hosts, nil
}

func (c *Client) SetHosts(ctx context.Context, hosts []Host) error {
	next, err := NormalizeHosts(hosts)
	if err != nil {
		return err
	}
	// 同一时间只有一个请求能修改映射及重载 dnsmasq.
	select {
	case dhcpWrites <- struct{}{}:
		defer func() { <-dhcpWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	previous, err := c.Hosts(ctx)
	if err != nil || slices.Equal(previous, next) {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 提交后即使浏览器断开也完成重载. 回滚时再核对记录, 保护外部并发修改.
	ctx = context.WithoutCancel(ctx)
	if err := c.writeHosts(ctx, previous, next); err != nil {
		return err
	}
	if err := c.reloadHosts(ctx, next); err != nil {
		start := time.Now()
		undoErr := c.writeHosts(ctx, next, previous)
		if undoErr == nil {
			undoErr = c.reloadHosts(ctx, previous)
		}
		logStep(ctx, "hosts.rollback", start, undoErr)
		if undoErr != nil {
			return errors.New("openwrt: hosts rollback failed")
		}
		return err
	}
	return nil
}

func (c *Client) writeHosts(ctx context.Context, prev, next []Host) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	data, err := json.Marshal(hostsUpdate{Previous: prev, Next: next})
	if err != nil {
		return errResponse
	}
	var result statusBuffer
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", hostsWriteCode)
	cmd.Stdin, cmd.Stdout = bytes.NewReader(data), &result
	if c.runUCICommand(ctx, cmd) != nil {
		return errUnavailable
	}
	switch string(result) {
	case "ok":
		return nil
	case "conflict":
		return ErrHostConflict
	default:
		return errResponse
	}
}

func (c *Client) reloadHosts(ctx context.Context, want []Host) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	start := time.Now()
	err := c.run(exec.CommandContext(ctx, "/etc/init.d/dnsmasq", "reload"))
	if err == nil {
		var got []Host
		got, err = c.Hosts(ctx)
		if err == nil && !slices.Equal(got, want) {
			err = errResponse
		}
	}
	logStep(ctx, "hosts.reload", start, err)
	if err != nil {
		return errUnavailable
	}
	return nil
}
