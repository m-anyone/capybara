package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/diagnostics"
)

func captureSteps(t *testing.T, level slog.Level) (context.Context, *bytes.Buffer) {
	t.Helper()
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: level}))
	return diagnostics.NewRequest(diagnostics.WithLogger(t.Context(), logger)), &output
}

// 用统一的敏感值前缀覆盖命令、标准输入、配置快照和原始错误.
func checkSteps(t *testing.T, ctx context.Context, output *bytes.Buffer, want ...string) {
	t.Helper()
	if strings.Contains(output.String(), "private-") {
		t.Fatal("private command data leaked into diagnostic logs")
	}
	dec := json.NewDecoder(output)
	var steps []string
	for dec.More() {
		var event diagnostics.Entry
		if err := dec.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.RequestID == "" || event.RequestID != diagnostics.RequestID(ctx) {
			t.Fatal("missing request ID on command step")
		}
		steps = append(steps, event.Level+" "+event.Action+" "+event.Result)
	}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps = %v, want %v", steps, want)
	}
}

func TestWiFiRollbackDiagnostics(t *testing.T) {
	for _, failUndo := range []bool{false, true} {
		ctx, output := captureSteps(t, slog.LevelInfo)
		c := testClient(t)
		testWiFiFiles(t, c)
		reloads := 0
		c.run = func(cmd *exec.Cmd) error {
			if cmd.Path == "/sbin/wifi" {
				reloads++
				if reloads == 1 {
					return errors.New("private-error")
				}
				return nil
			}
			if cmd.Args[2] == wifiRollbackCode {
				if failUndo {
					return errors.New("private-rollback")
				}
				return nil
			}
			return json.NewEncoder(cmd.Stdout).Encode(wifiResult{State: "ok", Before: "private-old", After: "private-new"})
		}
		ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "private-old-ssid"}
		err := c.EditWiFi(ctx, ref, "private-new-ssid", "private-pass")
		want := []string{"INFO wifi.commit success", "ERROR wifi.reload failed"}
		if failUndo {
			if err != ErrWiFiRollback {
				t.Fatal(err)
			}
			want = append(want, "ERROR wifi.rollback failed")
		} else {
			if err != errUnavailable {
				t.Fatal(err)
			}
			want = append(want, "INFO wifi.reload success", "INFO wifi.rollback success")
		}
		checkSteps(t, ctx, output, want...)
	}
}

func TestSetupTrafficDiagnostics(t *testing.T) {
	ctx, output := captureSteps(t, slog.LevelInfo)
	f := fakeNLBW{t: t, files: fstest.MapFS{"usr/bin/apk": {Mode: 0755}}, interval: "1", missingIndex: true}
	if err := f.client().SetupTraffic(ctx, "missing"); err != nil {
		t.Fatal(err)
	}
	checkSteps(t, ctx, output, "WARN traffic.install retry", "INFO traffic.update success", "INFO traffic.install success",
		"INFO traffic.configure success", "INFO traffic.enable success", "INFO traffic.start success")
}

func TestUCIDiagnostics(t *testing.T) {
	ctx, output := captureSteps(t, slog.LevelDebug)
	exit := exec.CommandContext(ctx, "/bin/sh", "-c", "exit 7").Run()
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error { return exit }
	if err := c.runUCIScript(ctx, "private-command", "private-value", nil); err != errUnavailable {
		t.Fatal(err)
	}
	var event struct {
		ExitCode   int
		Reason     string
		DurationMs *int64
	}
	if err := json.Unmarshal(output.Bytes(), &event); err != nil || event.ExitCode != 7 || event.Reason != "command" || event.DurationMs == nil {
		t.Fatalf("missing diagnostic metadata: %+v, %v", event, err)
	}
	checkSteps(t, ctx, output, "DEBUG system.uci failed")
}
