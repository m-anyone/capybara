import { useEffect, useRef, useState } from "react";
import { runSpeedTest, type SpeedProgress } from "../api/speed";

const initial: SpeedProgress = {
  phase: "latency", progress: 0, latency: null, jitter: null, download: null, upload: null,
};
type State = "idle" | "running" | "stopped" | "done" | "failed";

export function useSpeedTest(onChange: (session: null) => void) {
  const [state, setState] = useState<State>("idle");
  const [sample, setSample] = useState(initial);
  const [error, setError] = useState("");
  const task = useRef<AbortController | null>(null);

  useEffect(() => () => task.current?.abort(), []);

  function stop() {
    task.current?.abort();
    task.current = null;
    setState("stopped");
  }

  async function start() {
    if (task.current) return;
    const controller = new AbortController();
    task.current = controller;
    setState("running");
    setError("");
    setSample(initial);
    try {
      // 取消后用户可以立即重测. 上一次任务的延迟回包只属于它自己的控制器.
      const result = await runSpeedTest(controller.signal, progress => {
        if (!controller.signal.aborted) setSample({ ...progress });
      });
      if (controller.signal.aborted) return;
      if (!result) return onChange(null);
      setSample(result);
      setState("done");
    } catch (cause) {
      if (controller.signal.aborted) return;
      setState("failed");
      setError(cause instanceof Error ? cause.message : "测速失败, 请重试");
    } finally {
      if (task.current === controller) task.current = null;
    }
  }

  return { state, sample, error, start, stop };
}
