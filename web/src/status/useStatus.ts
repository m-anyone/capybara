import { useEffect, useRef, useState } from "react";
import type { Session } from "../api/session";
import { append } from "./history";
import { createRefresh, initialStatus } from "./refresh";

export function useStatus(system: Session["system"], onChange: (session: Session | null) => void, visible: boolean) {
  const [state, setState] = useState(initialStatus);
  const [history, setHistory] = useState(() => append([], system, state.updatedAt.getTime()));
  // 保持轮询计时器稳定, 交给最新的父组件回调处理会话变更.
  const listener = useRef(onChange);
  useEffect(() => { listener.current = onChange; }, [onChange]);
  const [{ start, setAuto, setVisible, refresh, signOut, rename }] = useState(() => createRefresh(
    state.auto,
    (session, updatedAt) => {
      // 仅在新会话数据到达时采样, 切换页面和刷新动画共用已有记录.
      if (session) setHistory(points => append(points, session.system, updatedAt.getTime()));
      listener.current(session);
    },
    patch => setState(status => ({ ...status, ...patch })),
  ));

  useEffect(start, [start]);
  useEffect(() => setVisible(visible), [visible, setVisible]);
  return { ...state, history, setAuto, refresh, signOut, rename };
}
