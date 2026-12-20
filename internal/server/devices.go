package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type connectedDevice struct {
	openwrt.Device
	Note string `json:"note"`
}

func (a *api) devices(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if r.Method == http.MethodPut {
		a.setDeviceNote(w, r)
		return
	}

	// 以实时设备列表为准, 仅按 MAC 补充用户备注.
	ctx := r.Context()
	devices, err := a.router.Devices(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	macs := make([]string, len(devices))
	for i, device := range devices {
		macs[i] = device.MAC
	}
	notes, err := a.db.DeviceNotes(ctx, macs)
	if err != nil {
		failure(w, err)
		return
	}
	result := make([]connectedDevice, len(devices))
	for i, device := range devices {
		if device.Addresses == nil {
			device.Addresses = []string{}
		}
		result[i] = connectedDevice{Device: device, Note: notes[device.MAC]}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Devices []connectedDevice `json:"devices"`
	}{result})
}

func (a *api) setDeviceNote(w http.ResponseWriter, r *http.Request) {
	var mac string
	var raw, before json.RawMessage
	if !readObject(w, r, 2048, map[string]any{"mac": &mac, "note": &raw, "expectedNote": &before}) {
		return
	}
	mac = openwrt.DeviceMAC(mac)
	note, ok := parseDeviceNote(raw)
	expected, valid := parseDeviceNote(before)
	if mac == "" || !ok || !valid {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// 设备可能已离线. 冲突时直接返回事务中读到的备注, 让用户核对后再确认.
	status := http.StatusOK
	if err := a.db.SetDeviceNote(r.Context(), mac, expected, note); err != nil {
		var conflict *store.DeviceNoteConflict
		if !errors.As(err, &conflict) {
			failure(w, err)
			return
		}
		status, note = http.StatusPreconditionFailed, conflict.Current
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(store.DeviceNote{MAC: mac, Note: note})
}

// 设备编辑和配置导入共用校验. 先检查控制字符, 再去掉首尾空白.
func parseDeviceNote(raw json.RawMessage) (string, bool) {
	var note string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &note) != nil || !validNoteEncoding(raw) ||
		strings.IndexFunc(note, unicode.IsControl) >= 0 {
		return "", false
	}
	note = strings.TrimSpace(note)
	return note, utf8.RuneCountInString(note) <= 64
}

// encoding/json 会将非法 UTF-8 和孤立代理项静默转为 U+FFFD.
// 对已通过 JSON 语法检查的字符串验证转义对, 保留用户输入的原始字符.
func validNoteEncoding(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		v, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		if !utf16.IsSurrogate(rune(v)) {
			continue
		}
		if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return false
		}
		w, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if utf16.DecodeRune(rune(v), rune(w)) == utf8.RuneError {
			return false
		}
		i += 6
	}
	return true
}
