import { Card } from "@heroui/react";
import { lazy, startTransition, Suspense, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { currentSession, message, type Session } from "./api/session";
import { Login } from "./components/Login";
import { SessionScreen } from "./components/SessionScreen";
import stylesheet from "./style.css?url";

// 通过会话校验后再加载状态页和设备编辑组件.
const Overview = lazy(() => import("./components/Overview"));

function App() {
  // undefined 表示会话待确认, null 表示已确认未登录.
  const [session, setSession] = useState<Session | null>();
  const [error, setError] = useState("");

  function restoreSession() {
    setError("");
    // 加载管理页面时保留正在播放的动画, 连接失败时保留当前页面地址.
    currentSession().then(data => startTransition(() => setSession(data)))
      .catch(cause => setError(message(cause)));
  }

  useEffect(restoreSession, []);

  // 退出或会话过期后清除上次的页面地址, 下次登录从状态页开始.
  useEffect(() => {
    if (session === null && location.hash) history.replaceState(null, "", location.pathname + location.search);
  }, [session]);

  if (session !== null) {
    const pending = <SessionScreen error={error} onRetry={restoreSession} />;
    return (
      <Suspense fallback={pending}>
        {session ? <Overview session={session} onChange={setSession} /> : pending}
      </Suspense>
    );
  }

  return (
    <main className="login-page">
      <Card className="router-card">
        <div className="landscape" aria-hidden="true" />
        <Card.Content className="panel">
          <div className="brand"><img src="/capybara.svg" width="42" height="42" alt="" />卡皮巴拉</div>
          <Login onLogin={setSession} />
        </Card.Content>
      </Card>
    </main>
  );
}

// UTM 转发并发连接时可能重置请求. 在入口脚本加载后再获取合并的样式.
// 复用 React Aria 的标识, 让触摸手势规则通过同源样式表生效.
const root = document.getElementById("root")!;
const link = document.createElement("link");
link.id = "react-aria-pressable-style";
link.rel = "stylesheet";
link.href = stylesheet;
link.onload = () => createRoot(root).render(<App />);
link.onerror = () => {
  const retry = document.createElement("button");
  retry.textContent = "样式加载失败, 点击重试";
  retry.onclick = () => location.reload();
  root.replaceChildren(retry);
};
document.head.append(link);
