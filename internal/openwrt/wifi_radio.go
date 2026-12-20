package openwrt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
)

// 无线模式和宽度在 OpenWrt 中合并为一个 htmode. 空功率表示恢复驱动默认值.
type WiFiRadioInput struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Channel  string `json:"channel"`
	HTMode   string `json:"htmode"`
	TXPower  string `json:"txpower"`
}

type WiFiRadioSettings struct {
	Revision       string   `json:"revision"`
	Channel        string   `json:"channel"`
	HTMode         string   `json:"htmode"`
	TXPower        string   `json:"txpower"`
	Channels       []int    `json:"channels"`
	DFS            []int    `json:"dfs"`
	HTModes        []string `json:"htmodes"`
	Powers         []int    `json:"powers"`
	SSIDs          []string `json:"ssids"`
	CurrentChannel *int     `json:"currentChannel,omitempty"`
	CurrentWidth   *int     `json:"currentWidth,omitempty"`
	CurrentPower   *int     `json:"currentPower,omitempty"`
}

var radioRevision = regexp.MustCompile("^[0-9a-f]{32}$")
var radioMode = regexp.MustCompile("^(NOHT|HT40[+-]|(HT|VHT|HE|EHT)(20|40|80|160|320|80[+]80))$")

func radioNumber(s string, min, max int) bool {
	v, err := strconv.Atoi(s)
	return err == nil && v >= min && v <= max && strconv.Itoa(v) == s
}

func ValidWiFiRadioInput(v WiFiRadioInput) bool {
	return wifiSection.MatchString(v.ID) && len(v.ID) <= 64 && radioRevision.MatchString(v.Revision) &&
		validRadioFields(v.Channel, v.HTMode, v.TXPower)
}

func validRadioFields(channel, mode, power string) bool {
	return (channel == "auto" || channel == "" || radioNumber(channel, 1, 196)) &&
		(mode == "" || radioMode.MatchString(mode)) &&
		(power == "" || radioNumber(power, 0, 60))
}

// 版本只取决于配置和受影响的 AP. 实际信道、客户端变化和自动功率调整不影响正在编辑的表单.
func (r WiFiRadio) revision(country string) string {
	s := r.Settings
	data, _ := json.Marshal([]any{r.ID, r.Band, r.Disabled, country, s.Channel, s.HTMode, s.TXPower, s.SSIDs})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

func (c *Client) SetWiFiRadio(ctx context.Context, v WiFiRadioInput) error {
	if !ValidWiFiRadioInput(v) {
		return ErrInvalidWiFi
	}
	return c.changeWiFi(ctx, wifiChange{Radio: &v})
}

// 与热点增删改共用写锁. 提交前重新获取能力和配置, 写入脚本还会逐字节比对这份快照.
func (c *Client) checkRadio(ctx context.Context, change wifiChange) (string, error) {
	var snapshot struct {
		wifiSnapshot
		Recover []string `json:"recover"`
	}
	if err := c.runUCIScript(ctx, wifiRadioCheckCode, change, &snapshot); err != nil {
		return "", err
	}
	if len(snapshot.Recover) > 0 {
		return "", c.recoverBeforeWiFiWrite(ctx, change.Guarded, snapshot.Recover)
	}
	v := *change.Radio
	for _, radio := range snapshot.config().Radios {
		if radio.ID != v.ID || radio.Settings == nil {
			continue
		}
		s := radio.Settings
		if snapshot.Before == "" || s.Revision != v.Revision {
			return "", ErrWiFiConflict
		}
		if v.Channel == s.Channel && v.HTMode == s.HTMode && v.TXPower == s.TXPower {
			return "", nil
		}
		if !s.accepts(v, radio.Band, snapshot.Details[v.ID].Frequencies) {
			return "", ErrInvalidWiFi
		}
		return snapshot.Before, nil
	}
	return "", ErrWiFiConflict
}

func (s *WiFiRadioSettings) accepts(v WiFiRadioInput, band string, freqs []radioFrequency) bool {
	if v.TXPower != s.TXPower && len(s.Powers) == 0 {
		return false
	}
	if v.TXPower != s.TXPower && v.TXPower != "" {
		p, err := strconv.Atoi(v.TXPower)
		if err != nil || !slices.Contains(s.Powers, p) {
			return false
		}
	}
	if v.Channel == s.Channel && v.HTMode == s.HTMode {
		return true
	}
	if v.HTMode != s.HTMode && !slices.Contains(s.HTModes, v.HTMode) {
		return false
	}
	if v.Channel == "auto" || (v.Channel == "" && s.Channel == "") {
		// 自动选信道时也必须至少存在一组完整的可用子信道.
		for _, ch := range s.Channels {
			if supportsWidth(band, v.HTMode, ch, freqs) {
				return true
			}
		}
		return false
	}
	ch, err := strconv.Atoi(v.Channel)
	if err != nil || !slices.Contains(s.Channels, ch) {
		return false
	}
	return supportsWidth(band, v.HTMode, ch, freqs)
}
