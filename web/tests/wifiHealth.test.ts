import { strict as assert } from "node:assert";
import { test } from "node:test";
import { mt6000WithSharedWiFi, simulateWiFi } from "../dev/wifiSimulation.ts";
import { wifiAPI } from "../src/api/wifi.ts";

test("健康检查请求只提交热点 ID 和版本, 按频段匹配, 过滤额外字段", async t => {
  const api = simulateWiFi();
  const home = (await api.loadWiFi())!.networks[0];
  const checks = (await api.checkWiFiHealth(home))!;
  const { signal } = new AbortController();
  const fetch = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/wifi-health");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.equal(init.signal, signal);
    assert.deepEqual(JSON.parse(String(init.body)), { id: home.id, revision: home.revision });
    return Response.json({ checks: checks.toReversed().map(item => ({ ...item, extra: "ignored" })) });
  });
  assert.deepEqual(await wifiAPI.checkWiFiHealth(home, signal), checks);
  for (const invalid of [{ id: "a".repeat(129) }, { id: "" }, { revision: "" }]) {
    await assert.rejects(wifiAPI.checkWiFiHealth({ ...home, ...invalid }), { status: 400 });
  }
  assert.equal(fetch.mock.calls.length, 1);
  fetch.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await wifiAPI.checkWiFiHealth(home), null);
  for (const status of [409, 429, 503]) {
    fetch.mock.mockImplementation(() => new Response(null, { status }));
    await assert.rejects(wifiAPI.checkWiFiHealth(home), { status, action: "wifiHealth" });
  }
});

test("健康检查拒绝遗漏, 重复, 错误网卡或未知状态", async t => {
  const api = simulateWiFi();
  const home = (await api.loadWiFi())!.networks[0];
  const [first, ...rest] = (await api.checkWiFiHealth(home))!;
  const fetch = t.mock.method(globalThis, "fetch");
  for (const checks of [
    null, [], rest, [first, ...rest, first], [rest[0], ...rest], [first, ...rest.slice(0, -1), rest.at(-2)],
    ...[{ key: "other" }, { radio: "radio2" }, { status: "yes" }, { detail: "" }, { detail: "x\ny" }, { detail: 1 }]
      .map(value => [{ ...first, ...value }, ...rest]),
  ]) {
    fetch.mock.mockImplementation(() => Response.json({ checks }));
    await assert.rejects(wifiAPI.checkWiFiHealth(home), { status: 0, action: "wifiHealth" });
  }
});

test("模拟检查区分部分故障, 本地网络, 共享网络和已停用网络, 检查保留原配置", async () => {
  const api = simulateWiFi(mt6000WithSharedWiFi());
  const before = await api.loadWiFi();
  const [home, iot, shared] = before!.networks;
  assert.ok((await api.checkWiFiHealth(home))!.every(c => c.status === "pass"));
  assert.deepEqual((await api.checkWiFiHealth(iot))!.filter(c => c.status === "skip").map(c => c.key), ["dns", "internet"]);
  assert.ok((await api.checkWiFiHealth(shared))!.some(c => c.status === "unknown"));
  assert.deepEqual(await api.loadWiFi(), before);
  api.set5GHzState("failed");
  const checks = (await api.checkWiFiHealth(home))!;
  assert.deepEqual(checks.filter(c => c.status === "fail").map(c => c.radio), ["radio1"]);
  const disabled = (await api.setWiFiEnabled(home, false))!.networks[0];
  await assert.rejects(api.checkWiFiHealth(home), { status: 409 });
  assert.ok((await api.checkWiFiHealth(disabled))!.every(c => c.status === "skip"));
});
