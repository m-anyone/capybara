package server

import (
	"context"
	"sync"
	"sync/atomic"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

type wifiBandKey struct{ network, radio string }

type wifiFaultLog struct {
	started atomic.Uint64
	mu      sync.Mutex
	applied uint64
	failed  map[wifiBandKey]string
}

// 多个页面可能并发刷新. 只处理比上一次成功采样更新的快照, 以免迟到的请求复活已恢复的故障.
func (l *wifiFaultLog) record(ctx context.Context, sample uint64, config openwrt.WiFiConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if sample <= l.applied {
		return
	}
	l.applied = sample
	// 按现有热点及网卡重建故障集. 启动、雷达检测和状态未知期间沿用上次故障, 明确运行或停用后清除.
	next := make(map[wifiBandKey]string)
	for _, network := range config.Networks {
		if network.Disabled {
			continue
		}
		for _, id := range [...]string{network.Radio, network.Secondary} {
			if id == "" {
				continue
			}
			key := wifiBandKey{network.ID, id}
			previous := l.failed[key]
			reason := previous
			for _, band := range network.Runtime {
				if band.Radio != id {
					continue
				}
				switch band.State {
				case "running", "disabled":
					reason = ""
				case "failed":
					reason = wifiFaultReason(band.Reason)
				}
				break
			}
			if reason != "" {
				next[key] = reason
				if reason != previous {
					diagnostics.Warn(ctx, wifiFaultAction(config.Radios, id), "failed", diagnostics.Reason(reason))
				}
			}
		}
	}
	l.failed = next
}

// 热点标识和网卡标识仅用于内存去重. 日志使用固定动作码及经过校验的原因.
func wifiFaultAction(radios []openwrt.WiFiRadio, id string) string {
	for _, radio := range radios {
		if radio.ID == id {
			switch radio.Band {
			case "2g", "5g", "6g":
				return "wifi.ap_" + radio.Band
			}
		}
	}
	return "wifi.ap"
}

func wifiFaultReason(reason string) string {
	switch reason {
	case "setup_failed", "radio_down", "ap_missing", "ap_disabled", "unavailable", "config_changed":
		return reason
	default:
		return "unknown"
	}
}
