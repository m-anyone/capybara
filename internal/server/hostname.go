package server

import (
	"errors"
	"net/http"

	"capybara/internal/openwrt"
)

func (a *api) hostname(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !allowWrite(w, r) || !a.authorized(w, r, sessionID(r)) {
		return
	}
	name, ok := readField(w, r, "hostname", 512)
	if !ok {
		return
	}
	if !openwrt.ValidHostname(name) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := a.router.SetHostname(r.Context(), name); err != nil {
		if errors.Is(err, openwrt.ErrInvalidHostname) {
			w.WriteHeader(http.StatusBadRequest)
		} else {
			failure(w, err)
		}
		return
	}
	// 写入后从设备重新获取状态, 使返回值与 GET /api/session 一致.
	a.status(w, r)
}
