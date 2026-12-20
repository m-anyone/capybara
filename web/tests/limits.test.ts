import { strict as assert } from "node:assert";
import { test } from "node:test";
import { formatMbps, loadLimits, parseMbps, saveLimit, type DeviceLimit, type DeviceLimitUpdate } from "../src/api/limits.ts";
import { message, SessionError } from "../src/api/session.ts";

const endpoint = "/api/session/device-limits";
const mac = "02:ab:cd:ef:12:34";
const limit = { mac, upload: 1, download: 10_000_000 };
const cleared = { mac, upload: 0, download: 0 };
const config = { limits: [limit], active: false, offloading: true };

test("Mbps 按十进制转换为整数 Kbps, 最小步长 0.001, 留空或填 0 表示不限速", () => {
  for (const [input, expected] of [
    ["", 0], ["  ", 0], ["0", 0], ["0.000", 0], [".5", 500], ["0.001", 1], [" 0001.010 ", 1010],
    ["1.001", 1001], ["4.095", 4095], ["12.3", 12300], ["9999.999", 9_999_999], ["10000.000", 10_000_000],
  ] as const) {
    assert.equal(parseMbps(input), expected);
    assert.equal(parseMbps(formatMbps(expected)), expected);
  }
  assert.equal(formatMbps(0), "");
  assert.equal(formatMbps(12500), "12.5");
  assert.equal(formatMbps(1), "0.001");
  for (const invalid of ["-1", "+1", ".", "1.", "0.0001", "1.0000", "10000.001", "10001", "1e3", "Infinity", "2,5", "2 Mbps"]) {
    assert.equal(parseMbps(invalid), null, invalid);
  }
});

test("同源读取支持取消, 返回规范化的 MAC, 规则生效状态和分载提示", async t => {
  const { signal } = new AbortController();
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, endpoint);
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    assert.equal(init.signal, signal);
    assert.equal(init.body, undefined);
    return Response.json({ ...config, limits: [{ ...limit, mac: mac.toUpperCase() }] });
  });
  assert.deepEqual(await loadLimits(signal), config);
});

test("设置, 修改和取消限速都提交同一设备的原始双向速率", async t => {
  const sent: DeviceLimitUpdate[] = [];
  const signal = new AbortController().signal;
  t.mock.method(AbortSignal, "timeout", (ms: number) => {
    assert.equal(ms, 60_000);
    return signal;
  });
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, endpoint);
    assert.equal(init.method, "PUT");
    assert.equal(init.signal, signal);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    const row = JSON.parse(String(init.body));
    sent.push(row);
    return Response.json({ ...config, limits: row.upload || row.download ? [row] : [] });
  });
  const edited = { ...limit, mac: mac.toUpperCase(), active: true };
  assert.deepEqual(await saveLimit(edited, cleared), config);
  const oneWay = { ...limit, upload: 0 };
  assert.deepEqual((await saveLimit(oneWay, edited))?.limits, [oneWay]);
  assert.deepEqual((await saveLimit(cleared, oneWay))?.limits, []);
  assert.deepEqual(sent, [
    { ...limit, expected: { upload: 0, download: 0 } },
    { ...oneWay, expected: { upload: 1, download: 10_000_000 } },
    { ...cleared, expected: { upload: 0, download: 10_000_000 } },
  ]);
});

test("原限速已变化时要求重新加载后再次确认, 每次操作只写入一次", async t => {
  const id = "1234567890abcdef";
  const api = t.mock.method(globalThis, "fetch", async () =>
    new Response("internal detail", { status: 412, headers: { "X-Request-ID": id } }));
  for (const [next, expected] of [[limit, cleared], [{ ...limit, upload: 10 }, limit], [cleared, limit]]) {
    await assert.rejects(saveLimit(next, expected), err => err instanceof SessionError && err.status === 412
      && /限速已变化.*重新加载.*再次确认/.test(message(err))
      && message(err).includes(id) && !message(err).includes("internal detail"));
  }
  assert.equal(api.mock.callCount(), 3);
});

test("限速保存待确认时提示系统自动重试并保留日志请求编号", async t => {
  const id = "1234567890abcdef";
  const api = t.mock.method(globalThis, "fetch", async () =>
    new Response("internal detail", { status: 409, headers: { "X-Request-ID": id } }));
  await assert.rejects(saveLimit(limit, cleared), err => err instanceof SessionError && err.status === 409
    && /待确认.*自动重试.*稍后刷新.*日志/.test(message(err))
    && message(err).includes(id) && !message(err).includes("internal detail"));
  assert.equal(api.mock.callCount(), 1);
});

test("校验单播 MAC 和整数范围, 拦截非法写入及格式错误或 MAC 重复的响应", async t => {
  const api = t.mock.method(globalThis, "fetch");
  const invalid = [
    { mac: "00:00:00:00:00:00" }, { mac: "01:00:00:00:00:01" }, { mac: "device" },
    { upload: "1" }, { upload: -1 }, { upload: 0.1 }, { download: 10_000_001 }, { download: null },
  ].map(patch => ({ ...limit, ...patch }));
  for (const row of invalid) await assert.rejects(saveLimit(row as DeviceLimit, cleared), SessionError);
  for (const row of [...invalid, undefined, null, { mac, upload: 0 }, { ...limit, mac: "02:ab:cd:ef:12:35" }]) {
    await assert.rejects(saveLimit(limit, row as DeviceLimit), err => err instanceof SessionError && err.status === 400);
  }
  assert.equal(api.mock.callCount(), 0);
  for (const patch of [
    { active: 0 }, { offloading: undefined }, { limits: null }, { limits: [limit, { ...limit, mac: mac.toUpperCase() }] },
    ...invalid.map(row => ({ limits: [row] })),
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...config, ...patch }));
    await assert.rejects(loadLimits(), err => err instanceof SessionError && err.status === 0);
  }
});

test("限速接口处理会话过期, 缺少内核支持和服务故障", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadLimits(), null);
  assert.equal(await saveLimit(limit, cleared), null);
  for (const [status, expected] of [[400, /无效/], [424, /nftables/], [503, /稍后重试/]] as const) {
    api.mock.mockImplementation(() => new Response("internal detail", { status }));
    for (const call of [loadLimits, () => saveLimit(limit, cleared)]) {
      await assert.rejects(call(), err => err instanceof SessionError && err.status === status
        && expected.test(message(err)) && !message(err).includes("internal detail"));
    }
  }
});
