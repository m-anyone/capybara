package update

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func expectSpace(t *testing.T, err error, target string, required, available int64) {
	t.Helper()
	var got *SpaceError
	want := SpaceError{Target: target, RequiredBytes: required, AvailableBytes: available}
	if !errors.Is(err, ErrStorage) || !errors.As(err, &got) || *got != want {
		t.Fatalf("got %#v, want %+v", err, want)
	}
}

func TestUpdateSpaceVolumes(t *testing.T) {
	const block = 4096
	p := NewProgram(filepath.Join(t.TempDir(), "state.db"))
	p.path = filepath.Join(t.TempDir(), "capybara")
	trialFile(t, p.database, strings.Repeat("d", block))
	trialFile(t, p.database+"-wal", "x")
	const programBytes = block + 1
	const required = systemReserve + 2*block + 2*2*block
	program := volume{device: 1, block: block, available: required}
	data := program
	p.probeVolume = func(dir string) (volume, error) {
		switch dir {
		case filepath.Dir(p.path):
			return program, nil
		case filepath.Dir(p.database):
			return data, nil
		}
		t.Fatal("unexpected path", dir)
		return volume{}, os.ErrNotExist
	}
	// 同一设备上的两次采样取较小值. 程序和数据库都按分配块向上取整, 系统余量只计一次.
	if err := p.checkSpace(programBytes); err != nil {
		t.Fatal(err)
	}
	data.available--
	expectSpace(t, p.checkSpace(programBytes), "shared", required, required-1)

	// 独立分区有各自的可用空间和块大小, 另一分区的富余容量无法用于本分区.
	data = volume{device: 2, block: 2 * block, available: systemReserve + 4*block}
	program.available = 0
	expectSpace(t, p.checkSpace(programBytes), "program", systemReserve+2*block, 0)
	program.available = systemReserve + 2*block
	if err := p.checkSpace(programBytes); err != nil {
		t.Fatal(err)
	}
	data.available = systemReserve
	expectSpace(t, p.checkSpace(programBytes), "database", systemReserve+4*block, systemReserve)

	// 等待确认的候选程序已经占用了磁盘空间, 此时只需额外预留运行空间和数据库开销.
	program.available = systemReserve
	data.available = systemReserve + 4*block
	if err := p.checkSpace(0); err != nil {
		t.Fatal(err)
	}
	program.available--
	expectSpace(t, p.checkSpace(0), "program", systemReserve, systemReserve-1)
}

func TestUpdateSpaceUnavailable(t *testing.T) {
	dir := t.TempDir()
	p := NewProgram(filepath.Join(dir, "state.db"))
	p.path = filepath.Join(dir, "capybara")
	if err := p.checkSpace(1); err != ErrStorage {
		t.Fatal("missing db", err)
	}
	trialFile(t, p.database, "data")
	v, err := readVolume(dir)
	if err != nil || v.block <= 0 || v.available < 0 {
		t.Fatal(v, err)
	}
	if _, err := readVolume(p.database); err != ErrStorage {
		t.Fatal("not a directory", err)
	}
	p.probeVolume = func(string) (volume, error) { return volume{}, os.ErrPermission }
	if err := p.checkSpace(1); err != ErrStorage {
		t.Fatal("unknown free space", err)
	}
	if err := os.Symlink(p.database, p.database+"-wal"); err != nil {
		t.Fatal(err)
	}
	if _, err := databaseSize(p.database); err != ErrStorage {
		t.Fatal("symlinked WAL", err)
	}
}
