package firmware

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func sealTestGPT(raw []byte) {
	header := raw[512:604]
	binary.LittleEndian.PutUint32(header[88:], crc32.ChecksumIEEE(raw[1024:34*512]))
	clear(header[16:20])
	binary.LittleEndian.PutUint32(header[16:], crc32.ChecksumIEEE(header))
}

// 构造一个缩小的 OpenWrt combined-efi 镜像. 第 2 个表项的长度是 128 扇区.
func testCombined() (rootFS, []byte) {
	fs := rootFS{EFIStart: 64, EFISectors: 448, Start: 512, Sectors: 256, Bytes: 128 << 10, BlockSize: 4096}
	raw := make([]byte, (512+128+63)*512)
	le := binary.LittleEndian
	raw[450] = 0xee
	le.PutUint32(raw[454:], 1)
	le.PutUint32(raw[458:], 672)
	le.PutUint16(raw[510:], 0xaa55)
	h := raw[512:]
	copy(h, "EFI PART")
	le.PutUint32(h[8:], 0x10000)
	le.PutUint32(h[12:], 92)
	le.PutUint64(h[24:], 1)
	le.PutUint64(h[32:], 672)
	le.PutUint64(h[40:], 34)
	le.PutUint64(h[48:], 639)
	le.PutUint64(h[72:], 2)
	le.PutUint32(h[80:], 128)
	le.PutUint32(h[84:], 128)
	part := func(index int, guid string, start, end uint64) {
		entry := raw[1024+(index-1)*128:]
		id, _ := hex.DecodeString(guid)
		copy(entry, id)
		entry[31] = byte(index)
		le.PutUint64(entry[32:], start)
		le.PutUint64(entry[40:], end)
	}
	part(1, efiGUID, 64, 511)
	part(2, linuxGUID, 512, 639)
	part(128, biosGUID, 34, 63)
	sealTestGPT(raw)
	copy(raw[512*512:], ext4Sample(16, 2))
	raw[640*512-1] = 42
	return fs, raw
}

func packCombined(t *testing.T, raw []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func combinedFiles(t *testing.T, compressed []byte) (string, *os.File) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "firmware.bin")
	if err := os.WriteFile(path, compressed, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(dir, "root-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.Close() })
	return path, out
}

func TestExtractRoot(t *testing.T) {
	for _, expand := range []bool{true, false} {
		fs, raw := testCombined()
		if !expand {
			fs.Bytes = 64 << 10
			clear(raw[1024+127*128 : gptPrefix])
			sealTestGPT(raw)
			raw = raw[:640*512]
		}
		path, out := combinedFiles(t, append(packCombined(t, raw), "fwtool"...))
		got, err := extractRoot(t.Context(), path, fs, out)
		body := raw[512*512 : 640*512]
		hash := sha256.Sum256(body)
		want := rootImage{Start: 512, Sectors: 128, BlockSize: 4096, Bytes: 64 << 10, Digest: hex.EncodeToString(hash[:])}
		data, readErr := io.ReadAll(out)
		if err != nil || got != want || readErr != nil || !bytes.Equal(body, data) {
			t.Fatal(got, err, readErr)
		}
		if _, err := extractRoot(t.Context(), path, fs, out); err != errStorage {
			t.Fatal("overwriting a non-empty output")
		}
	}
}

func TestRootGPTRejectsInvalidLayout(t *testing.T) {
	for name, offset := range map[string]int{
		"MBR": 450, "disk size": 458, "hybrid MBR": 462,
		"magic": 512, "header size": 512 + 12, "table location": 512 + 72,
		"item count": 512 + 80, "item size": 512 + 84, "last sector": 512 + 48, "backup header": 512 + 32,
		"EFI type": 1024, "EFI start": 1024 + 32, "EFI end": 1024 + 40,
		"root type": 1152, "root start": 1152 + 32, "root end": 1152 + 40,
		"extra partition": 1280, "BIOS type": gptPrefix - 128, "BIOS overlap": gptPrefix - 128 + 41,
		"header CRC": 512 + 16, "table CRC": 1152 + 16,
	} {
		fs, raw := testCombined()
		raw[offset] ^= 1
		if name != "header CRC" && name != "table CRC" {
			sealTestGPT(raw)
		}
		if _, err := rootGPT(bytes.NewReader(raw), fs); err != errVerify {
			t.Fatal(name, err)
		}
	}
}

func TestExtractRootRejectsDamagedImage(t *testing.T) {
	fs, raw := testCombined()
	data := packCombined(t, raw)
	path, out := combinedFiles(t, data)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := extractRoot(ctx, path, fs, out); err != context.Canceled {
		t.Fatal(err)
	}
	for name, image := range map[string][]byte{
		"truncated gzip": data[:len(data)-1], "short root": packCombined(t, raw[:640*512-1]),
		"extra data": packCombined(t, append(raw, 0)), "non-gzip": raw,
	} {
		path, out := combinedFiles(t, image)
		if _, err := extractRoot(t.Context(), path, fs, out); err != errVerify {
			t.Fatal(name, err)
		}
	}
	fs.Bytes = 32 << 10
	if _, err := extractRoot(t.Context(), path, fs, out); err != errVerify {
		t.Fatal("larger filesystem", err)
	}
	fs.Bytes = 128 << 10
	fs.Sectors = 127
	if _, err := rootGPT(bytes.NewReader(raw), fs); err != errVerify {
		t.Fatal("partition too small", err)
	}
	fs.Sectors = 256
	copy(raw[512*512:], ext4Sample(17, 2))
	path, out = combinedFiles(t, packCombined(t, raw))
	if _, err := extractRoot(t.Context(), path, fs, out); err != errVerify {
		t.Fatal("filesystem exceeds image partition", err)
	}
}
