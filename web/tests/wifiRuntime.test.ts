import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadWiFi, type WiFiNetwork } from "../src/api/wifi.ts";
import { networkRuntime } from "../src/wifi/runtime.ts";

const radios = [
  { id: "high", band: "5g", disabled: false },
  { id: "low", band: "2g", disabled: false },
];
const network: WiFiNetwork = {
  revision: "a".repeat(32),
  id: "home", ssid: "Home", radio: "high", secondary: "low", encryption: "psk2",
  disabled: false, internet: true, canToggle: true, canChangeBands: true,
};

test("双频状态按照网卡 ID 对应, 固定展示 2.4 GHz 和 5 GHz, 单侧故障显示原因", async t => {
  const runtime = [
    { radio: "low", state: "running", key: "private" },
    { radio: "high", state: "failed", reason: "setup_failed", ifname: "private" },
    { radio: "other", state: "failed" },
  ];
  t.mock.method(globalThis, "fetch", async () => Response.json({ radios, networks: [{ ...network, runtime }] }));
  const config = await loadWiFi();
  assert.ok(config);
  assert.deepEqual(config.networks[0].runtime, [
    { radio: "high", state: "failed", reason: "setup_failed" },
    { radio: "low", state: "running" },
  ]);
  const result = networkRuntime(config.networks[0], radios);
  assert.deepEqual(result.bands.map(band => [band.name, band.state]), [["2.4 GHz", "running"], ["5 GHz", "failed"]]);
  assert.equal(result.partial, true);
  assert.deepEqual(result.details, ["5 GHz 网卡启动重试次数已用尽"]);
});

test("缺失、重复和意外的运行状态只影响对应频段", async t => {
  const low = { radio: "low", state: "running" };
  const high = { radio: "high", state: "running" };
  const networks = [[low], [low, high, high], [low, null, { radio: "high", state: "unsupported" }]]
    .map(runtime => ({ ...network, runtime }));
  t.mock.method(globalThis, "fetch", async () => Response.json({ radios, networks }));
  const config = await loadWiFi();
  assert.ok(config);
  for (const row of config.networks) {
    const result = networkRuntime(row, radios);
    assert.deepEqual(result.bands.map(b => b.state), ["running", "unknown"]);
    assert.equal(result.partial, false);
    assert.deepEqual(result.details, ["5 GHz 暂时无法读取热点状态"]);
  }
});

test("雷达检测和启动期间保持独立状态, 支持停用和旧版接口", () => {
  for (const state of ["dfs", "starting", "running"] as const) {
    const result = networkRuntime({ ...network, runtime: [
      { radio: "high", state }, { radio: "low", state: "running" },
    ] }, radios);
    assert.equal(result.partial, false);
    assert.deepEqual(result.details, []);
    assert.deepEqual(result.bands.map(b => b.state), ["running", state]);
  }
  assert.deepEqual(networkRuntime({ ...network, disabled: true }, radios).bands.map(b => b.state), ["disabled", "disabled"]);
  const single = networkRuntime({ ...network, secondary: undefined, connected: 0 }, radios);
  assert.deepEqual(single.bands.map(b => b.state), ["unknown"]);
});
