package openwrt

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"maps"
	"net"
	"os"
	"strconv"
	"strings"
)

// nlbwmon 的 database.h 和 timing.h 定义了 ARM64 磁盘格式.
const nlbwRecordSize = 72

func hashTrafficFile(f *os.File, date string, rows map[string]Traffic) (string, error) {
	var header [40]byte
	h := sha256.New()
	io.WriteString(h, f.Name()+"\x00")
	src := io.TeeReader(io.LimitReader(f, maxTrafficFile+1), h)
	if strings.HasSuffix(f.Name(), ".gz") {
		r, err := gzip.NewReader(src)
		if err != nil {
			return "", errResponse
		}
		defer r.Close()
		src = r
	}
	if _, err := io.ReadFull(src, header[:]); err != nil {
		return "", errResponse
	}
	entries := binary.BigEndian.Uint32(header[4:8])
	timestamp := binary.BigEndian.Uint32(header[8:12])
	days := binary.BigEndian.Uint32(header[32:36])
	if string(header[:4]) != "nlbm" || strconv.Itoa(int(timestamp)) != date || header[16] != 2 || days != 1 {
		return "", errResponse
	}
	// 一直读到 EOF, 同时核对 gzip 尾部的校验值. 限制异常归档的解压量.
	length := int64(entries) * nlbwRecordSize
	if length > maxTrafficFile {
		return "", errResponse
	}
	if rows != nil {
		src = bufio.NewReader(src)
		if err := verifyTrafficRows(src, entries, rows); err != nil {
			return "", err
		}
		length = 0 // 记录已读完, 继续检查 EOF 和校验值.
	}
	if n, err := io.Copy(io.Discard, io.LimitReader(src, length+1)); err != nil || n != length {
		return "", errResponse
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// 只在归档提交前按源 MAC 核对 out_bytes 和 in_bytes. 以 nlbw -t 的结果为上限,
// 每次累加前检查剩余额度, 同时发现漏行和字节数溢出.
func verifyTrafficRows(src io.Reader, entries uint32, rows map[string]Traffic) error {
	var record [nlbwRecordSize]byte
	seen := make(map[string]Traffic, len(rows))
	for range entries {
		if _, err := io.ReadFull(src, record[:]); err != nil {
			return errResponse
		}
		mac := DeviceMAC(net.HardwareAddr(record[8:14]).String())
		if mac == "" {
			continue
		}
		up := binary.BigEndian.Uint64(record[48:56])
		down := binary.BigEndian.Uint64(record[64:72])
		row, ok := rows[mac]
		total := seen[mac]
		if !ok || up > row.Upload-total.Upload || down > row.Download-total.Download {
			return errResponse
		}
		seen[mac] = Traffic{Upload: total.Upload + up, Download: total.Download + down}
	}
	if !maps.Equal(seen, rows) {
		return errResponse
	}
	return nil
}
