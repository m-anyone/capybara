import { Button, Label, Spinner, Switch } from "@heroui/react";
import { useEffect, useState } from "react";
import { loadLogs, type DebugState, type LogEntry } from "../api/logs";
import { message } from "../api/session";
import { Icon } from "../components/Icon";
import { clockDuration } from "../format";
import { debugRemaining, logLines } from "./entries";
import type { LogList, OnExpire } from "./useLogs";

export function DebugSwitch({ state, logs }: { state: DebugState; logs: LogList }) {
  const [seconds, setSeconds] = useState(() => debugRemaining(state, 0));
  useEffect(() => {
    const start = performance.now();
    const tick = () => setSeconds(debugRemaining(state, performance.now() - start));
    tick();
    if (!state.debugUntil) return;
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, [state]);
  return (
    <Switch isDisabled={logs.saving || logs.stale} isSelected={seconds > 0} onChange={logs.toggleDebug}>
      <Switch.Content>
        <Label>调试模式 <span>{seconds > 0 ? "剩余 " + clockDuration(seconds).slice(-5) : "30 分钟"}</span></Label>
        <Switch.Control><Switch.Thumb /></Switch.Control>
      </Switch.Content>
    </Switch>
  );
}

function download(rows: LogEntry[]) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob([logLines(rows) + "\n"], { type: "application/x-ndjson" }));
  link.download = `capybara-logs-${new Date().toLocaleDateString("sv-SE")}.jsonl`;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

export function LogExport({ rows, onChange }: { rows: LogEntry[]; onChange: OnExpire }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function save() {
    if (busy || !rows.length) return;
    setBusy(true);
    setError("");
    try {
      // 再次校验登录状态, 将点击时的筛选结果原样导出, 保持与暂停刷新的页面一致.
      if (!await loadLogs()) return onChange(null);
      download(rows);
    } catch (cause) {
      setError(message(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <Button size="sm" variant="secondary" isPending={busy} isDisabled={!rows.length} onPress={save}>
        {busy ? <Spinner size="sm" color="current" /> : <Icon name="download" />}导出日志
      </Button>
      {error && <p className="text-danger">{error}</p>}
    </>
  );
}
