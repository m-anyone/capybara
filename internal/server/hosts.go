package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"capybara/internal/openwrt"
)

type hostRecords []openwrt.Host

// 列表中的每一行也严格匹配字段. 只有显式的空数组表示清空全部托管记录.
func (hosts *hostRecords) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return openwrt.ErrInvalidHosts
	}
	rows := hostRecords{}
	for dec.More() {
		var row openwrt.Host
		if len(rows) >= openwrt.MaxHosts || !decodeFields(dec, map[string]any{"name": &row.Name, "ip": &row.IP}) {
			return openwrt.ErrInvalidHosts
		}
		rows = append(rows, row)
	}
	if end, err := dec.Token(); err != nil || end != json.Delim(']') {
		return openwrt.ErrInvalidHosts
	}
	*hosts = rows
	return nil
}

func (a *api) hosts(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodPut {
		var input hostRecords
		var revision string
		if !readObject(w, r, 96<<10, map[string]any{"hosts": &input, "revision": &revision}) {
			return
		}
		if !openwrt.ValidHostsRevision(revision) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		records, err := openwrt.NormalizeHosts(input)
		if err == nil {
			err = a.router.SetHosts(ctx, revision, records)
		}
		if err != nil {
			switch {
			case errors.Is(err, openwrt.ErrInvalidHosts):
				w.WriteHeader(http.StatusBadRequest)
			case errors.Is(err, openwrt.ErrHostConflict):
				w.WriteHeader(http.StatusConflict)
			case errors.Is(err, openwrt.ErrHostsChanged):
				w.WriteHeader(http.StatusPreconditionFailed)
			default:
				failure(w, err)
			}
			return
		}
	}
	records, err := a.router.Hosts(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	if records == nil {
		records = []openwrt.Host{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Hosts    []openwrt.Host `json:"hosts"`
		Revision string         `json:"revision"`
	}{records, openwrt.HostsRevision(records)})
}
