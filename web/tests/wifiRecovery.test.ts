import { strict as assert } from "node:assert";
import { test } from "node:test";
import { simulateWiFi } from "../dev/wifiSimulation.ts";
import { SessionError } from "../src/api/session.ts";
import { wifiAPI } from "../src/api/wifi.ts";

const recovered = "X-Capybara-WiFi-Recovered";
const input = { radio: "radio0", ssid: "Guest", password: "example-key", encryption: "sae" as const, internet: true };

test("热点及网卡写入区分等待恢复和上次编辑已恢复, 使用本地文案和日志请求编号", async t => {
  const { radios, networks } = (await simulateWiFi().loadWiFi())!;
  const home = networks[0];
  const writes = [
    () => wifiAPI.addWiFi(input),
    () => wifiAPI.deleteWiFi(home),
    () => wifiAPI.updateWiFi(home, { newSSID: "Study" }),
    () => wifiAPI.editWiFi(home, "Study"),
    () => wifiAPI.setWiFiEnabled(home, false),
    () => wifiAPI.setWiFiBands(home, ["radio1"]),
    () => wifiAPI.setWiFiAccess(home, false, false, false),
    () => wifiAPI.setWiFiRadio(radios[0], { channel: "6", htmode: "HE20", txpower: "" }),
  ];
  const headers = { "X-Log-Request-ID": "0123456789abcdef", "X-Request-ID": "1111111111111111" };
  const mock = t.mock.method(globalThis, "fetch", async () => new Response("internal", { status: 424, headers }));
  for (const write of writes) {
    await assert.rejects(write(), { status: 424, message: /等待恢复.*自动重试.*稍后.*0123456789abcdef/ });
  }
  mock.mock.mockImplementation(() => new Response("internal", { status: 409, headers: { ...headers, [recovered]: "1" } }));
  for (const write of writes) {
    await assert.rejects(write(), error => error instanceof SessionError && error.status === 409 &&
      error.action === "wifiRecovered" && /已恢复.*重新确认.*0123456789abcdef/.test(error.message));
  }
});

test("普通新增冲突保留原错误类型, 恢复标记只在写入返回 409 时生效", async t => {
  const mock = t.mock.method(globalThis, "fetch", async () => new Response(null, {
    status: 409, headers: { [recovered]: "0" },
  }));
  await assert.rejects(wifiAPI.addWiFi(input), { status: 409, action: "wifi", message: /同名网络/ });
  mock.mock.mockImplementation(() => new Response(null, { status: 503, headers: { [recovered]: "1" } }));
  await assert.rejects(wifiAPI.addWiFi(input), { status: 503, message: /暂时失败/ });
  mock.mock.mockImplementation(() => new Response(null, { status: 409, headers: { [recovered]: "1" } }));
  await assert.rejects(wifiAPI.loadWiFi(), { status: 409, action: "wifi" });
});
