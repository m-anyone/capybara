import { useEffect, useState } from "react";
import { loadDeviceBlocks } from "../api/deviceBlocks";
import { loadDevices, type Device } from "../api/devices";
import { message } from "../api/session";
import { useSetting } from "../hooks/useSetting";

export type SessionExpired = (session: null) => void;
export type DeviceList = ReturnType<typeof useDeviceList>;

export function useDeviceList(active: boolean, onChange: SessionExpired) {
  const [rows, setRows] = useState<Device[]>();
  const [error, setError] = useState("");
  const [updated, setUpdated] = useState<Date>();
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [blockTarget, setBlockTarget] = useState<Device | "list">();
  const [blockNames, setBlockNames] = useState(new Map<string, string>());
  const blocks = useSetting(loadDeviceBlocks, onChange, active ? 0 : null);

  // 名单独立于在线设备. 每次打开弹窗都重新读取, 保存时只核对目标 MAC.
  function showBlocks(target: Device | "list") {
    blocks.clear();
    blocks.retry();
    setBlockTarget(target);
  }

  // 拉黑可能使设备立即离线, 仅在本次设备页内保留确认时的主机名.
  function rememberBlocked(device: Device) {
    if (device.hostname) setBlockNames(names => new Map(names).set(device.mac, device.hostname));
  }

  useEffect(() => {
    if (!active) {
      setBlockTarget(undefined);
      setBlockNames(new Map());
      blocks.clear();
      setRows(undefined);
      setError("");
      setUpdated(undefined);
      return;
    }
    let pending: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout>;
    let feedback: ReturnType<typeof setTimeout>;

    function cancel() {
      clearTimeout(timer);
      clearTimeout(feedback);
      pending?.abort();
    }
    // 每轮完成后再安排下一轮. 保存备注后的刷新会中止旧请求, 保护刚写入的内容.
    async function refresh() {
      cancel();
      if (document.hidden) return;
      pending = new AbortController();
      const { signal } = pending;
      setBusy(true);
      try {
        const devices = await loadDevices(AbortSignal.any([signal, AbortSignal.timeout(10_000)]));
        if (signal.aborted) return;
        if (!devices) return onChange(null);
        setRows(devices);
        setUpdated(new Date());
        setError("");
      } catch (cause) {
        if (!signal.aborted) setError(message(cause));
      } finally {
        if (!signal.aborted) {
          feedback = setTimeout(() => setBusy(false), 450);
          timer = setTimeout(refresh, 10_000);
        }
      }
    }
    void refresh();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      cancel();
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [active, attempt, onChange]);

  const refresh = () => setAttempt(value => value + 1);
  function saved(mac: string, note: string) {
    setRows(rows => rows?.map(row => row.mac === mac ? { ...row, note } : row));
    refresh();
  }
  return {
    rows, updated, error, busy, refresh, saved,
    blocks, blockTarget, blockNames, rememberBlocked, showBlocks, closeBlocks: () => setBlockTarget(undefined),
  };
}
