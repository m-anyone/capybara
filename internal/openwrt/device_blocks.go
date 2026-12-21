package openwrt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrDeviceBlockChanged     = errors.New("openwrt: device block changed")
	ErrDeviceBlockUnsupported = errors.New("openwrt: incompatible WiFi MAC filter")
)

// 拉黑备注与本次规则一起生效和清除.
type DeviceBlock struct {
	MAC  string `json:"mac"`
	Note string `json:"note"`
}

func ValidDeviceBlockNote(note string) bool {
	return utf8.ValidString(note) && strings.IndexFunc(note, unicode.IsControl) < 0 &&
		utf8.RuneCountInString(strings.TrimSpace(note)) <= 64
}

type wifiBlock struct {
	DeviceBlock
	Expected bool `json:"expected"`
	Blocked  bool `json:"blocked"`

	// 成功和冲突均在无线写锁内回读正式名单.
	current []DeviceBlock
}

func (c *Client) DeviceBlocks(ctx context.Context) ([]DeviceBlock, error) {
	var rows []DeviceBlock
	if err := c.runUCIScript(ctx, deviceBlockReadCode, nil, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, ErrDeviceBlockUnsupported
	}
	if err := validateDeviceBlocks(rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func validateDeviceBlocks(rows []DeviceBlock) error {
	if rows == nil {
		return errResponse
	}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		mac := row.MAC
		if mac == "" || DeviceMAC(mac) != mac || seen[mac] || !ValidDeviceBlockNote(row.Note) ||
			row.Note != strings.TrimSpace(row.Note) {
			return errResponse
		}
		seen[mac] = true
	}
	return nil
}

func (c *Client) SetDeviceBlocked(ctx context.Context, device DeviceBlock, expected, blocked bool) ([]DeviceBlock, error) {
	device.MAC = DeviceMAC(device.MAC)
	if device.MAC == "" || expected == blocked || !ValidDeviceBlockNote(device.Note) {
		return nil, ErrInvalidWiFi
	}
	device.Note = strings.TrimSpace(device.Note)
	change := &wifiBlock{DeviceBlock: device, Expected: expected, Blocked: blocked}
	err := c.changeWiFi(ctx, wifiChange{Block: change})
	return change.current, err
}

func (b *wifiBlock) confirm(ctx context.Context, c *Client, scope wifiReloadScope) error {
	// 无线重载异步生效. 给常规切换留出时间, DFS 等较长等待交给共用的 WiFi 恢复任务.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		var status string
		if err := c.runUCIScript(ctx, wifiReloadStatusCode, scope, &status); err != nil {
			return ErrWiFiEditPending
		}
		switch status {
		case "conflict":
			return ErrDeviceBlockUnsupported
		case "ready":
			rows, err := c.DeviceBlocks(ctx)
			if err != nil {
				return ErrWiFiEditPending
			}
			b.current = rows
			i := slices.IndexFunc(rows, func(d DeviceBlock) bool { return d.MAC == b.MAC })
			if (i >= 0) != b.Blocked || i >= 0 && rows[i].Note != b.Note {
				return ErrDeviceBlockChanged
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ErrWiFiEditPending
		case <-time.After(250 * time.Millisecond):
		}
	}
}
