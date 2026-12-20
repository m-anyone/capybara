package update

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgramStageAndConfirm(t *testing.T) {
	const binary = "#!/bin/sh\n[ \"$1\" = version ] || exit 1\necho 1.12.3\n"
	asset := packageAsset(t, binary, "capybara")
	program := NewProgram(filepath.Join(t.TempDir(), "state.db"))
	trialFile(t, program.database, "database")
	program.path = filepath.Join(t.TempDir(), "capybara")
	trialFile(t, program.path, "old")
	program.client.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == latestURL {
			return response(200, metadata(asset)), nil
		}
		return response(200, asset), nil
	})
	r, err := program.Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := program.stage(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}
	checkTrialFile(t, program.path, "old")
	checkTrialFile(t, program.staged, binary)
	if err := program.verify(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if r.digest == program.payload || program.payload != sha256.Sum256([]byte(binary)) {
		t.Fatal("expected binary digest")
	}
	// 即使替换的文件报告了预期版本, 内容变化仍中止安装.
	if err := os.WriteFile(program.staged, []byte(binary+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := program.verify(t.Context(), r); !errors.Is(err, ErrVerification) {
		t.Fatal("accepted modified executable")
	}
	path := program.staged
	if _, err := program.Latest(t.Context()); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal("expected changed program to be retained", err)
	}
	checkTrialFile(t, path, binary+"\n")
	moveCleanupFile(t, path, filepath.Join(t.TempDir(), "changed"))
	if _, err := program.Latest(t.Context()); err != nil {
		t.Fatal(err)
	}
	asset = packageAsset(t, strings.Replace(binary, "1.12.3", "1.11.1", 1), "capybara")
	if err := program.stage(t.Context(), r, nil); err != ErrVerification {
		t.Fatalf("stale digest: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("partial download retained")
	}
	r, err = program.Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := program.stage(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}
	if err := program.verify(t.Context(), r); err != ErrVerification {
		t.Fatal("accepted wrong version")
	}
	program.Discard()
	checkTrialFile(t, program.path, "old")
}

func TestInstalledExecutableRequired(t *testing.T) {
	p := NewProgram(filepath.Join(t.TempDir(), "state.db"))
	p.path = filepath.Join(t.TempDir(), "capybara")
	trialFile(t, p.path, "another binary")
	if p.Supported() || p.Download(t.Context(), Release{}, nil) == nil || p.Restart(t.Context(), Release{}) == nil {
		t.Fatal("unrelated binary selected for update")
	}
}
