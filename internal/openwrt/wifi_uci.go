package openwrt

import (
	"context"
	"os/exec"
	"regexp"
	"time"
)

var wifiWrites = make(chan struct{}, 1)
var wifiManagedName = regexp.MustCompile(`^cbw[0-9a-f]{8}$`)

type wifiNetworkManager interface {
	prepareWiFiNetwork(context.Context, string, bool, *bool, *bool, *WiFiAccessSnapshot) (wifiProvision, error)
	removeWiFiNetwork(context.Context, string) error
}

type wifiPower struct {
	WiFiRef
	Enabled bool `json:"enabled"`
}

type wifiChange struct {
	Radio    *WiFiRadioInput `json:"radio,omitempty"`
	Edit     *wifiEdit       `json:"edit,omitempty"`
	Power    *wifiPower      `json:"power,omitempty"`
	Add      *WiFiInput      `json:"add,omitempty"`
	Delete   *WiFiRef        `json:"delete,omitempty"`
	Toggle   *WiFiRef        `json:"toggle,omitempty"`
	Bands    *WiFiRef        `json:"bands,omitempty"`
	Radios   []string        `json:"radios,omitempty"`
	Internet bool            `json:"internet"`
	LAN      *bool           `json:"lan,omitempty"`
	Admin    *bool           `json:"admin,omitempty"`
	Target   string          `json:"target,omitempty"`
	Expect   string          `json:"expect,omitempty"`
	Current  string          `json:"current,omitempty"`
	Check    bool            `json:"check"`

	// 仅在持锁准备网段时使用浏览器快照.
	expectedAccess *WiFiAccessSnapshot
}

type wifiResult struct {
	State   string `json:"state"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Current string `json:"current,omitempty"`
	LAN     bool   `json:"lan,omitempty"`
	Admin   bool   `json:"admin,omitempty"`
}

func (c *Client) WiFi(ctx context.Context) (WiFiConfig, error) {
	var cfg wifiSnapshot
	if err := c.runUCIScript(ctx, wifiReadCode, nil, &cfg); err != nil {
		return WiFiConfig{}, err
	}
	if cfg.Radios == nil || cfg.Networks == nil {
		return WiFiConfig{}, errResponse
	}
	// 所有热点共用一次控制口查询的时间预算, 避免接口重载时逐个累加超时.
	probe, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	for i := range cfg.Networks {
		n := &cfg.Networks[i]
		n.setRuntime(probe, cfg.Runtime[n.ID])
	}
	return cfg.config(), nil
}

func (c *Client) writeWiFi(ctx context.Context, change wifiChange) (wifiResult, error) {
	var result wifiResult
	script := wifiWriteCode
	if change.Radio != nil {
		script = wifiRadioWriteCode
	}
	if err := c.runUCIScript(ctx, script, change, &result); err != nil {
		return wifiResult{}, err
	}
	if result.Current != "" && !wifiManagedName.MatchString(result.Current) {
		return wifiResult{}, errResponse
	}
	switch result.State {
	case "invalid":
		return wifiResult{}, ErrInvalidWiFi
	case "conflict":
		return wifiResult{}, ErrWiFiConflict
	case "same":
		if !change.Check && (change.Edit != nil || change.Power != nil || change.Bands != nil || change.Toggle != nil && change.Current != "") {
			return result, nil
		}
	case "checked":
		if change.Check && result.Before != "" && (change.Add == nil || result.Current == "") {
			return result, nil
		}
	case "ok":
		if !change.Check && result.Before != "" && result.After != "" {
			return result, nil
		}
	}
	return wifiResult{}, errResponse
}

func (c *Client) changeWiFi(ctx context.Context, change wifiChange) error {
	return c.applyWiFi(ctx, change, c)
}

func (c *Client) applyWiFi(ctx context.Context, change wifiChange, manager wifiNetworkManager) (err error) {
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if change.Radio != nil {
		change.Expect, err = c.checkRadio(ctx, *change.Radio)
		if err != nil || change.Expect == "" {
			return err
		}
	}
	// 先核对 AP, 再按逻辑 WiFi 配置一次网段. 双频的两个接口使用同一个目标.
	if change.Add != nil || change.Toggle != nil {
		change.Check = true
		check, checkErr := c.writeWiFi(ctx, change)
		if checkErr != nil {
			return checkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		internet, lan, admin := change.Internet, change.LAN, change.Admin
		if change.Add != nil {
			internet, lan, admin = change.Add.Internet, &change.Add.LAN, &change.Add.Admin
		}
		setup, setupErr := manager.prepareWiFiNetwork(ctx, check.Current, internet, lan, admin, change.expectedAccess)
		if setupErr != nil {
			return setupErr
		}
		ctx = context.WithoutCancel(ctx)
		// 网络重载可能断开当前浏览器, 继续完成无线提交. 失败时按相反顺序恢复配置.
		defer func() {
			if err != nil && setup.Undo(ctx) != nil {
				err = ErrWiFiRollback
			}
		}()
		if !wifiManagedName.MatchString(setup.Name) || check.Current != "" && check.Current != setup.Name {
			return ErrWiFiConflict
		}
		change.Target, change.Current, change.Expect = setup.Name, check.Current, check.Before
		if change.Toggle != nil && change.LAN == nil {
			change.LAN = &check.LAN
		}
		if change.Toggle != nil && change.Admin == nil {
			change.Admin = &check.Admin
		}
		change.Check = false
	}
	return c.commitWiFi(context.WithoutCancel(ctx), change, manager)
}

func (c *Client) commitWiFi(ctx context.Context, change wifiChange, manager wifiNetworkManager) error {
	start := time.Now()
	result, err := c.writeWiFi(ctx, change)
	if result.State == "same" {
		return nil
	}
	logStep(ctx, "wifi.commit", start, err)
	if err != nil {
		return err
	}
	err = c.reloadWiFi(ctx)
	if err == nil && change.Delete != nil && result.Current != "" {
		err = manager.removeWiFiNetwork(ctx, result.Current)
	}
	if err != nil {
		// 恢复配置并重新加载都成功后才记为回滚完成.
		start := time.Now()
		undoErr := c.runUCIScript(ctx, wifiRollbackCode, result, nil)
		if undoErr == nil {
			undoErr = c.reloadWiFi(ctx)
		}
		logStep(ctx, "wifi.rollback", start, undoErr)
		if undoErr != nil {
			return ErrWiFiRollback
		}
		return err
	}
	return nil
}

func (c *Client) reloadWiFi(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	start := time.Now()
	err := c.run(exec.CommandContext(ctx, "/sbin/wifi", "reload"))
	logStep(ctx, "wifi.reload", start, err)
	if err != nil {
		return errUnavailable
	}
	return nil
}
