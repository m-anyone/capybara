package openwrt

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

func (t *Traffic) add(row Traffic) error {
	if row.Upload > math.MaxUint64-t.Upload || row.Download > math.MaxUint64-t.Download {
		return errResponse
	}
	t.Upload += row.Upload
	t.Download += row.Download
	return nil
}

func parseNLBW(out []byte) (map[string]Traffic, error) {
	totals := make(map[string]Traffic)
	err := scanNLBW(out, func(mac string, row Traffic) error {
		total := totals[mac]
		if err := total.add(row); err != nil {
			return err
		}
		totals[mac] = total
		return nil
	})
	if err != nil {
		return nil, err
	}
	return totals, nil
}

func parseNLBWDevice(out []byte, mac string) (Traffic, bool, error) {
	var target, others Traffic
	var present, recheck bool
	err := scanNLBW(out, func(addr string, row Traffic) error {
		if addr == mac {
			present = true
			return target.add(row)
		}
		// 其余设备的总和是每台设备的上界. 仅在总和溢出时回到逐设备校验.
		if others.add(row) != nil {
			recheck = true
		}
		return nil
	})
	if err != nil {
		return Traffic{}, false, err
	}
	if recheck {
		totals, err := parseNLBW(out)
		target, present = totals[mac]
		return target, present, err
	}
	return target, present, nil
}

type nlbwVisitor func(mac string, row Traffic) error

func nlbwDelim(dec *json.Decoder, want json.Delim) bool {
	got, err := dec.Token()
	return err == nil && got == want
}

// 直接在命令的输出缓冲上解码. 遇到 data 在前的响应时只预读列名, 数据行仍只解析一次.
func scanNLBW(out []byte, visit nlbwVisitor) error {
	dec := json.NewDecoder(bytes.NewReader(out))
	if !nlbwDelim(dec, '{') {
		return errResponse
	}
	var columns []string
	var seenData bool
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return errResponse
		}
		switch strings.ToLower(name) {
		case "columns":
			if columns != nil || dec.Decode(&columns) != nil || columns == nil {
				return errResponse
			}
		case "data":
			if seenData {
				return errResponse
			}
			seenData = true
			names := columns
			if names == nil {
				var header struct {
					Columns []string `json:"columns"`
				}
				if json.Unmarshal(out, &header) != nil {
					return errResponse
				}
				names = header.Columns
			}
			if err := scanNLBWRows(dec, names, visit); err != nil {
				return err
			}
		default:
			var ignored json.RawMessage
			if dec.Decode(&ignored) != nil {
				return errResponse
			}
		}
	}
	if !seenData || columns == nil || !nlbwDelim(dec, '}') {
		return errResponse
	}
	if _, err := dec.Token(); err != io.EOF {
		return errResponse
	}
	return nil
}

// 复用一行的列和原始字节. 直接读取整数以保留超过 2^53 的计数精度.
// 与 OpenWrt LuCI 一致, tx_bytes 为设备上传, rx_bytes 为设备下载.
func scanNLBWRows(dec *json.Decoder, columns []string, visit nlbwVisitor) error {
	macCol := slices.Index(columns, "mac")
	tx := slices.Index(columns, "tx_bytes")
	rx := slices.Index(columns, "rx_bytes")
	if macCol < 0 || tx < 0 || rx < 0 || !nlbwDelim(dec, '[') {
		return errResponse
	}
	row := make([]json.RawMessage, len(columns))
	for dec.More() {
		if dec.Decode(&row) != nil || len(row) != len(columns) {
			return errResponse
		}
		mac, err := nlbwMAC(row[macCol])
		if err != nil {
			return err
		}
		if mac == "" {
			continue
		}
		up, errUp := strconv.ParseUint(string(row[tx]), 10, 64)
		down, errDown := strconv.ParseUint(string(row[rx]), 10, 64)
		if errUp != nil || errDown != nil {
			return errResponse
		}
		if err := visit(mac, Traffic{Upload: up, Download: down}); err != nil {
			return err
		}
	}
	if !nlbwDelim(dec, ']') {
		return errResponse
	}
	return nil
}

func nlbwMAC(raw []byte) (string, error) {
	// Decoder 已校验 JSON 语法, 常见的纯文本地址可直接取引号内的内容.
	if len(raw) == 19 && raw[0] == '"' && bytes.IndexByte(raw, '\\') < 0 {
		return DeviceMAC(string(raw[1:18])), nil
	}
	var mac string
	if json.Unmarshal(raw, &mac) != nil {
		return "", errResponse
	}
	return DeviceMAC(mac), nil
}
