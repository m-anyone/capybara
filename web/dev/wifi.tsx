import { Button, Chip } from "@heroui/react";
import { useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import { WiFiPage } from "../src/wifi/WiFiPage";
import { simulateWiFi } from "./wifiSimulation";
import "../src/style.css";

const reset = () => location.reload();

function Lab() {
  const [hardware, setHardware] = useState(true);
  const api = useMemo(() => simulateWiFi(hardware), [hardware]);
  return (
    <main className="mx-auto max-w-6xl p-4 md:p-8">
      <header className="mb-6 flex items-center flex-wrap gap-3">
        <img src="/capybara.svg" alt="" width="38" height="38" />
        <h1 className="text-xl font-semibold">WiFi</h1>
        <Chip color="accent" variant="soft">本地模拟</Chip>
        <div className="ml-auto flex gap-2">
          <Button size="sm" variant="secondary" onPress={() => setHardware(!hardware)}>
            {hardware ? "模拟无无线设备" : "恢复无线设备"}
          </Button>
          <Button size="sm" variant="secondary" onPress={reset}>重置</Button>
        </div>
      </header>
      <WiFiPage key={String(hardware)} api={api} onChange={reset} />
      <p className="mt-4 text-sm text-muted">修改仅在当前页面生效. 刷新或切换模拟场景后重置.</p>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(<Lab />);
