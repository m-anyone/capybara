import { Card, Spinner } from "@heroui/react";
import { lazy, Suspense, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { currentSession, message, type Session } from "./api/session";
import { Login } from "./components/Login";
import stylesheet from "./style.css?url";

// 通过会话校验后再加载状态页和设备编辑组件.
const Overview = lazy(() => import("./components/Overview"));

function App() {
  // undefined 表示正在恢复会话, 避免已登录时短暂显示密码表单.
  const [session, setSession] = useState<Session | null>();
  const [error, setError] = useState("");

  useEffect(() => {
    currentSession().then(setSession).catch((cause) => {
      setError(message(cause));
      setSession(null);
    });
  }, []);

  // 退出或会话过期后清除上次的页面地址, 下次登录从状态页开始.
  useEffect(() => {
    if (session === null && location.hash) history.replaceState(null, "", location.pathname + location.search);
  }, [session]);

  if (session) {
    return (
      <Suspense fallback={<main className="login-page"><Spinner /></main>}>
        <Overview session={session} onChange={setSession} />
      </Suspense>
    );
  }

  return (
    <main className="login-page">
      <Card className="router-card">
        <div className="landscape" aria-hidden="true" />
        <Card.Content className="panel">
          <div className="brand"><img src="/capybara.svg" width="42" height="42" alt="" />卡皮巴拉</div>
          {session === undefined ? (
            <p className="flex items-center gap-2 text-muted" role="status">
              <Spinner size="sm" aria-hidden />正在连接路由器...
            </p>
          ) : <Login initialError={error} onLogin={data => { setError(""); setSession(data); }} />}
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
