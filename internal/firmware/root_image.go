package firmware

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"syscall"
)

type rootImage struct {
	Start, Sectors, Bytes, BlockSize uint64
	Digest                           string
}

const (
	gptPrefix = 34 * 512 // 保护 MBR, GPT 主头和 128 个分区表项.
	efiGUID   = "28732ac11ff8d211ba4b00a0c93ec93b"
	linuxGUID = "af3dc60f838472478e793d69d8477de4"
	basicGUID = "a2a0d0ebe5b9334487c068b6b72699c7"
	biosGUID  = "4861682149646f6e744e656564454649"
)

// 仅接受 OpenWrt ptgen 生成的固定布局. 校验主头和整张分区表后再使用扇区数.
func rootGPT(r io.Reader, fs rootFS) (rootImage, error) {
	var buf [gptPrefix]byte
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return rootImage{}, errVerify
	}
	h, entries := buf[512:512+92], buf[1024:]
	le := binary.LittleEndian
	sum := le.Uint32(h[16:])
	clear(h[16:20])
	if buf[450] != 0xee || le.Uint32(buf[454:]) != 1 || !allZero(buf[462:510]) || le.Uint16(buf[510:]) != 0xaa55 ||
		string(h[:8]) != "EFI PART" || le.Uint32(h[8:]) != 0x10000 || le.Uint32(h[12:]) != 92 ||
		le.Uint64(h[24:]) != 1 || le.Uint64(h[40:]) != 34 || le.Uint64(h[72:]) != 2 ||
		le.Uint32(h[80:]) != 128 || le.Uint32(h[84:]) != 128 ||
		crc32.ChecksumIEEE(h) != sum || crc32.ChecksumIEEE(entries) != le.Uint32(h[88:]) {
		return rootImage{}, errVerify
	}

	// 分区 1 与当前 EFI 完全一致, 分区 2 可比现有根分区短. 镜像最后一个
	// 可用扇区是根分区末尾, 另留 32 个表扇区和一个备份头扇区.
	efi, root := entries[:128], entries[128:256]
	efiEnd := le.Uint64(efi[40:])
	start, end := le.Uint64(root[32:]), le.Uint64(root[40:])
	rootType := hex.EncodeToString(root[:16])
	if hex.EncodeToString(efi[:16]) != efiGUID || rootType != linuxGUID && rootType != basicGUID ||
		fs.EFIStart < 34 || le.Uint64(efi[32:]) != fs.EFIStart || efiEnd < fs.EFIStart ||
		efiEnd >= start || efiEnd-fs.EFIStart+1 != fs.EFISectors ||
		start != fs.Start || start > end || end > math.MaxUint32-33 || end-start+1 > fs.Sectors ||
		le.Uint64(h[48:]) != end || le.Uint64(h[32:]) != end+33 || le.Uint32(buf[458:]) != uint32(end+33) {
		return rootImage{}, errVerify
	}
	// 可选的第 128 项仅占主分区表与 EFI 之间的 BIOS 引导区.
	stub := entries[127*128:]
	if !allZero(entries[256:127*128]) || !allZero(stub) &&
		(hex.EncodeToString(stub[:16]) != biosGUID || le.Uint64(stub[32:]) != 34 ||
			fs.EFIStart <= 34 || le.Uint64(stub[40:]) != fs.EFIStart-1) {
		return rootImage{}, errVerify
	}
	return rootImage{Start: start, Sectors: end - start + 1}, nil
}

func allZero(data []byte) bool {
	return len(bytes.Trim(data, "\x00")) == 0
}

// 从已核验的 combined-efi.img.gz 提取根分区副本. 只向调用方提供的空白临时文件写入.
func extractRoot(ctx context.Context, imagePath string, fs rootFS, out *os.File) (rootImage, error) {
	if err := ctx.Err(); err != nil {
		return rootImage{}, err
	}
	info, err := out.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return rootImage{}, errStorage
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return rootImage{}, errStorage
	}
	f, err := os.OpenFile(imagePath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return rootImage{}, errVerify
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return rootImage{}, errVerify
	}
	defer gz.Close()
	gz.Multistream(false) // fwtool 元数据可附在 gzip 数据流之后.
	image, err := rootGPT(gz, fs)
	if err != nil {
		return rootImage{}, err
	}
	size := int64(image.Sectors * 512)
	dir := filepath.Dir(out.Name())
	if !enoughSpace(dir, size) {
		return rootImage{}, errSpace
	}
	// 先跳过 EFI 再复制根分区. 分段检查取消和剩余空间, 防止并发任务占满 tmpfs.
	copyN := func(dst io.Writer, n int64) error {
		for n > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if dst != io.Discard && !enoughSpace(dir, n) {
				return errSpace
			}
			count, err := io.CopyN(dst, gz, min(4<<20, n))
			if errors.Is(err, syscall.ENOSPC) {
				return errSpace
			}
			if err != nil {
				return errVerify
			}
			n -= count
		}
		return nil
	}
	if err := copyN(io.Discard, int64(image.Start*512)-gptPrefix); err != nil {
		return rootImage{}, err
	}
	hash := sha256.New()
	if err := copyN(io.MultiWriter(out, hash), size); err != nil {
		return rootImage{}, err
	}
	// gen_image_generic.sh 在根分区后最多补齐 63 个零扇区. 读至 EOF 核验 gzip 校验和.
	tail, err := io.ReadAll(io.LimitReader(gz, 63*512+1))
	if err != nil || len(tail) > 63*512 || len(tail)%512 != 0 || !allZero(tail) {
		return rootImage{}, errVerify
	}
	image.Bytes, image.BlockSize, err = readExt4(out)
	if err != nil || image.Bytes > image.Sectors*512 || image.Bytes > fs.Bytes || image.BlockSize != fs.BlockSize {
		return rootImage{}, errVerify
	}
	image.Digest = hex.EncodeToString(hash.Sum(nil))
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return rootImage{}, errStorage
	}
	return image, ctx.Err()
}
