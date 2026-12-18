import { strict as assert } from "node:assert";
import { test } from "node:test";
import { message, SessionError } from "../src/api/session.ts";
import { formatBytes, loadTraffic, transferRate, type DeviceTraffic } from "../src/api/traffic.ts";

const mac = "02:ab:cd:ef:00:01";
const other = "02:ab:cd:ef:00:02";
const sample: DeviceTraffic = {
  mac, start: "2026-12-18T08:00:00+08:00",
  totals: [1, 3, 7, 30, 90].map(days => ({ upload: days * 10, download: days * 20 })),
};

test("按设备读取流量时编码 MAC, 复用同源请求和取消信号", async t => {
  const { signal } = new AbortController();
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/device-traffic?mac=02%3Aab%3Acd%3Aef%3A00%3A01");
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.equal(init.signal, signal);
    assert.equal(init.body, undefined);
    return Response.json(sample);
  });
  assert.deepEqual(await loadTraffic(mac.toUpperCase(), signal), sample);
});

test("流量查询校验单播 MAC, 响应设备, 带偏移的时间和五组字节数", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(sample));
  for (const invalid of [mac + "&mac=" + other, "00:00:00:00:00:00", "01:00:00:00:00:01"]) {
    await assert.rejects(loadTraffic(invalid), /MAC 地址无效/);
  }
  assert.equal(api.mock.callCount(), 0);
  api.mock.mockImplementation(() => new Response("invalid JSON"));
  await assert.rejects(loadTraffic(mac), err => err instanceof SessionError && err.status === 0);
  const rest = sample.totals.slice(1);
  for (const patch of [
    { mac: other }, { start: "2026-12-18T08:00:00" }, { start: "2026-02-30T08:00:00+08:00" },
    { totals: null }, { totals: rest }, { totals: [...sample.totals, sample.totals[0]] },
    ...[null, {}, { upload: -1, download: 0 }, { upload: 0, download: 1.2 },
      { upload: 1, download: "1" }, { upload: 2 ** 53, download: 0 }].map(row => ({ totals: [...rest, row] })),
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...sample, ...patch }));
    await assert.rejects(loadTraffic(mac), err => err instanceof SessionError && err.status === 0);
  }
});

test("过期会话返回空值, 统计周期和服务错误使用本地提示", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadTraffic(mac), null);
  for (const [status, expected] of [
    [409, "请将 nlbwmon 设置为按天统计"],
    [424, "路由器尚未安装 nlbwmon"],
    [502, "nlbwmon 服务未运行"],
    [503, "设备流量加载失败, 请稍后重试"],
  ] as const) {
    api.mock.mockImplementation(() => new Response("internal", { status }));
    await assert.rejects(loadTraffic(mac), err => err instanceof SessionError
      && err.status === status && message(err) === expected);
  }
});

test("按本期差值和实际采样间隔计算双向字节每秒", () => {
  const next = { ...sample, totals: [{ upload: 11, download: 30 }, ...sample.totals.slice(1)] };
  assert.deepEqual(transferRate(sample, next, 2500), { upload: 0.4, download: 4 });
  assert.deepEqual(transferRate(sample, sample, 30_000), { upload: 0, download: 0 });
  assert.deepEqual(transferRate(sample, { ...next, start: "2026-12-18T00:00:00Z" }, 500), { upload: 2, download: 20 });
});

test("跨设备, 跨周期, 计数回退和异常采样间隔都重新建立速率基线", () => {
  assert.equal(transferRate(sample, { ...sample, mac: other }, 1000), null);
  assert.equal(transferRate(sample, { ...sample, start: "2026-12-19T08:00:00+08:00" }, 1000), null);
  for (const row of [{ upload: 9, download: 21 }, { upload: 11, download: 19 }]) {
    assert.equal(transferRate(sample, { ...sample, totals: [row, ...sample.totals.slice(1)] }, 1000), null);
  }
  for (const ms of [-1, 0, NaN, Infinity, 120_001]) assert.equal(transferRate(sample, sample, ms), null);
});

test("按 1024 换算流量, 保留至多两位小数", () => {
  assert.equal(formatBytes(0), "0 B");
  assert.equal(formatBytes(1023), "1023 B");
  assert.equal(formatBytes(1024), "1 KB");
  assert.equal(formatBytes(1536), "1.5 KB");
  assert.equal(formatBytes(1024 ** 2 * 1.239), "1.24 MB");
  assert.equal(formatBytes(1024 ** 3), "1 GB");
  assert.equal(formatBytes(1024 ** 4), "1 TB");
  for (const invalid of [-1, NaN, Infinity]) assert.equal(formatBytes(invalid), "-");
});
