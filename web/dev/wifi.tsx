import { Button, Chip, ListBox, Select } from "@heroui/react";
import { useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import { WiFiPage } from "../src/wifi/WiFiPage";
import { runtimeLabels } from "../src/wifi/runtime";
import { mt6000WithSharedWiFi, simulateWiFi } from "./wifiSimulation";
import type { FiveGHzState } from "./radioSimulation";
import "../src/style.css";

const reset = () => location.reload();
const { disabled: _disabled, ...scenarios } = runtimeLabels;

function Lab() {
  const [hardware, setHardware] = useState(true);
  const [fiveGHz, setFiveGHz] = useState<FiveGHzState>("running");
  const api = useMemo(() => simulateWiFi(hardware && mt6000WithSharedWiFi()), [hardware]);

  function switchHardware() {
    setFiveGHz("running");
    setHardware(!hardware);
  }

  return (
    <main className="mx-auto max-w-6xl p-4 md:p-8">
      <header className="mb-6 flex items-center flex-wrap gap-3">
        <img src="/capybara.svg" alt="" width="38" height="38" />
        <h1 className="text-xl font-semibold">WiFi</h1>
        <Chip color="accent" variant="soft">本地模拟</Chip>
        <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
          {hardware && (
            <Select aria-label="模拟 5 GHz 状态" className="w-48" value={fiveGHz} onChange={key => {
              const next = Object.keys(scenarios).find(id => id === key) as FiveGHzState | undefined;
              if (!next) return;
              api.set5GHzState(next);
              setFiveGHz(next);
            }}>
              <Select.Trigger>
                <span className="mr-2 shrink-0 text-muted">5 GHz</span>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  {Object.entries(scenarios).map(([id, label]) => (
                    <ListBox.Item key={id} id={id} textValue={label}>{label}</ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>
          )}
          <div className="flex gap-2">
            <Button size="sm" variant="secondary" onPress={switchHardware}>
              {hardware ? "模拟无无线设备" : "恢复无线设备"}
            </Button>
            <Button size="sm" variant="secondary" onPress={reset}>重置</Button>
          </div>
        </div>
      </header>
      <WiFiPage key={hardware ? fiveGHz : "empty"} api={api} onChange={reset} />
      <p className="mt-4 text-sm text-muted">修改仅在当前页面生效. 刷新或切换无线设备后重置.</p>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(<Lab />);
