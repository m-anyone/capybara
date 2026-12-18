import { useCallback, useEffect, useState } from "react";
import { message, SessionError } from "../api/session";
import { loadTraffic, transferRate, type Bytes, type DeviceTraffic } from "../api/traffic";
import type { SessionExpired } from "./useDeviceList";

export function useTraffic(mac: string, onChange: SessionExpired) {
  const [data, setData] = useState<DeviceTraffic>();
  const [rate, setRate] = useState<Bytes | null>(null);
  const [failure, setFailure] = useState<{ status: number; text: string }>();
  const [attempt, setAttempt] = useState(0);
  const retry = useCallback(() => setAttempt(n => n + 1), []);

  useEffect(() => {
    let pending: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout>;
    let previous: { data: DeviceTraffic; time: number } | undefined;

    async function update() {
      pending = new AbortController();
      const { signal } = pending;
      const start = performance.now();
      try {
        const result = await loadTraffic(mac, AbortSignal.any([signal, AbortSignal.timeout(12_000)]));
        if (signal.aborted) return;
        if (!result) return onChange(null);
        const now = performance.now();
        setRate(previous ? transferRate(previous.data, result, now - previous.time) : null);
        previous = { data: result, time: now };
        setData(result);
        setFailure(undefined);
        // 跟随 nlbwmon 的刷新间隔, 慢请求期间保持单次在途.
        timer = setTimeout(update, Math.max(500, 2000 - (now - start)));
      } catch (cause) {
        if (signal.aborted) return;
        setFailure({ status: cause instanceof SessionError ? cause.status : 0, text: message(cause) });
      }
    }
    function cancel() {
      pending?.abort();
      clearTimeout(timer);
      previous = undefined;
    }
    function resume() {
      cancel();
      if (!document.hidden) void update();
    }
    setFailure(undefined);
    setRate(null);
    resume();
    document.addEventListener("visibilitychange", resume);
    return () => {
      cancel();
      document.removeEventListener("visibilitychange", resume);
    };
  }, [mac, attempt, onChange]);

  return { data, rate, failure, retry };
}
