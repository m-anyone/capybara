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

type trafficVisitor func(mac [6]byte, row Traffic) error

func hashTrafficFile(f *os.File, date string, rows map[string]Traffic) (string, error) {
	h := sha256.New()
	io.WriteString(h, f.Name()+"\x00")
	var visit trafficVisitor
	var seen map[string]Traffic
	if rows != nil {
		// 归档以 nlbw -t 的结果为上限, 每次累加前检查剩余额度.
		seen = make(map[string]Traffic, len(rows))
		visit = func(addr [6]byte, row Traffic) error {
			mac := DeviceMAC(net.HardwareAddr(addr[:]).String())
			if mac == "" {
				return nil
			}
			want, ok := rows[mac]
			total := seen[mac]
			if !ok || row.Upload > want.Upload-total.Upload || row.Download > want.Download-total.Download {
				return errResponse
			}
			seen[mac] = Traffic{Upload: total.Upload + row.Upload, Download: total.Download + row.Download}
			return nil
		}
	}
	if err := readTrafficFile(io.TeeReader(f, h), f.Name(), date, visit); err != nil {
		return "", err
	}
	if !maps.Equal(seen, rows) {
		return "", errResponse
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// 归档和重置共用盘上格式检查. 按源 MAC 读取 out_bytes 和 in_bytes.
func readTrafficFile(src io.Reader, name, date string, visit trafficVisitor) error {
	var header [40]byte
	src = io.LimitReader(src, maxTrafficFile+1)
	if strings.HasSuffix(name, ".gz") {
		r, err := gzip.NewReader(src)
		if err != nil {
			return errResponse
		}
		defer r.Close()
		src = r
	}
	if _, err := io.ReadFull(src, header[:]); err != nil {
		return errResponse
	}
	entries := binary.BigEndian.Uint32(header[4:8])
	timestamp := binary.BigEndian.Uint32(header[8:12])
	days := binary.BigEndian.Uint32(header[32:36])
	if string(header[:4]) != "nlbm" || strconv.Itoa(int(timestamp)) != date || header[16] != 2 || days != 1 {
		return errResponse
	}
	// 一直读到 EOF, 同时核对 gzip 尾部的校验值. 限制异常归档的解压量.
	length := int64(entries) * nlbwRecordSize
	if length > maxTrafficFile {
		return errResponse
	}
	if visit != nil {
		src = bufio.NewReader(src)
		var record [nlbwRecordSize]byte
		for range entries {
			if _, err := io.ReadFull(src, record[:]); err != nil {
				return errResponse
			}
			row := Traffic{Upload: binary.BigEndian.Uint64(record[48:56]), Download: binary.BigEndian.Uint64(record[64:72])}
			if err := visit([6]byte(record[8:14]), row); err != nil {
				return err
			}
		}
		length = 0 // 记录已读完, 继续检查 EOF 和校验值.
	}
	if n, err := io.Copy(io.Discard, io.LimitReader(src, length+1)); err != nil || n != length {
		return errResponse
	}
	return nil
}
