import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadPlan, rebootNow, savePlan, validPlan, type RebootPlan } from "../src/api/reboot.ts";
import { message, SessionError } from "../src/api/session.ts";

const plan = { enabled: true, time: "03:05", days: [1, 3, 7] };
const saved = { ...plan, routerTime: "2026-12-18T14:21:09+08:00" };

test("重启计划接受整天边界时刻和每周 1 到 7 天", () => {
  assert.ok(validPlan({ enabled: false, time: "00:00", days: [7] }));
  assert.ok(validPlan({ enabled: true, time: "23:59", days: [7, 1, 2, 3, 4, 5, 6] }));
});

test("重启时间, 启用状态或星期无效时在本地拦截", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const fields of [
    ...["", "3:05", "03:5", "24:00", "00:60", "00:00:00", "12:30\n", " 01:01", 123].map(time => ({ time })),
    ...[[], [1, 1], [0], [8], [1.5], ["2"], null, "2"].map(days => ({ days })),
    { enabled: 1 }, { enabled: "false" }, { enabled: false, days: [] },
  ]) {
    const invalid = { ...plan, ...fields } as RebootPlan;
    assert.equal(validPlan(invalid), false);
    await assert.rejects(savePlan(invalid, saved), /重启计划无效/);
    await assert.rejects(savePlan(plan, invalid), /重启计划无效/);
  }
  assert.equal(api.mock.callCount(), 0);
});

test("同源读取支持取消, 保存时只提交原计划与新计划的可写字段并附带写请求标记", async t => {
  const { signal } = new AbortController();
  const expected = { enabled: false, time: "04:00", days: [2, 3, 4] };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/reboot-plan");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    const headers = new Headers(init.headers);
    if (init.method === "GET") {
      assert.equal(init.signal, signal);
      assert.equal(init.body, undefined);
    } else {
      assert.equal(init.method, "PUT");
      assert.ok(init.signal instanceof AbortSignal);
      assert.equal(headers.get("X-Capybara-Request"), "1");
      assert.equal(headers.get("Content-Type"), "application/json");
      assert.deepEqual(JSON.parse(String(init.body)), { ...plan, expected });
    }
    return Response.json(saved);
  });
  assert.deepEqual(await loadPlan(signal), saved);
  assert.deepEqual(await savePlan(saved, { ...saved, ...expected }), saved);
  assert.equal(api.mock.callCount(), 2);
});

test("路由器时间保留原偏移, 拒绝缺少时区或无效的接口数据", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const routerTime of ["2024-02-29T00:00:00Z", "2026-11-01T03:01:01.987-04:00"]) {
    api.mock.mockImplementation(() => Response.json({ ...plan, routerTime }));
    assert.equal((await loadPlan())?.routerTime, routerTime);
  }
  for (const data of [
    null, plan, { ...saved, days: [2, 2] }, { ...saved, time: "24:00" },
    ...["2025-02-29T02:00:00Z", "2026-12-18T14:21:09", "2026-12-18T24:00:00Z", "invalid"]
      .map(routerTime => ({ ...plan, routerTime })),
  ]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(loadPlan(), SessionError);
  }
});

test("重启计划处理会话过期和服务错误, 返回本地错误提示", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadPlan(), null);
  assert.equal(await savePlan(plan, saved), null);
  for (const [status, reason] of [[400, /重启计划无效/], [503, /OpenWrt/]] as const) {
    api.mock.mockImplementation(() => new Response("server detail", { status }));
    await assert.rejects(savePlan(plan, saved), (err: unknown) => {
      assert.match(message(err), reason);
      assert.doesNotMatch(message(err), /server detail/);
      return true;
    });
  }
});

test("立即重启用独立 POST 提交, 与定时计划隔离", async t => {
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/reboot");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.equal(init.body, undefined);
    return new Response(null, { status: 202 });
  });
  assert.equal(await rebootNow(), true);
  assert.equal(api.mock.callCount(), 1);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await rebootNow(), null);
  api.mock.mockImplementation(() => new Response(null, { status: 429 }));
  await assert.rejects(rebootNow(), /已收到重启请求/);
  api.mock.mockImplementation(() => new Response(null, { status: 503 }));
  await assert.rejects(rebootNow(), /重启请求失败/);
});

test("立即重启遇到系统忙时提示稍后重试, 再次确认后才发送新请求", async t => {
  const id = "abcd1234abcd1234";
  const api = t.mock.method(globalThis, "fetch", async () =>
    new Response(null, { status: 423, headers: { "X-Request-ID": id } }));
  await assert.rejects(rebootNow(), (error: unknown) => {
    assert.ok(error instanceof SessionError);
    assert.equal(error.status, 423);
    assert.equal(message(error), `系统忙, 请稍后重试. (请求编号 ${id})`);
    return true;
  });
  assert.equal(api.mock.callCount(), 1);
  api.mock.mockImplementation(async () => new Response(null, { status: 202 }));
  assert.equal(await rebootNow(), true);
  assert.equal(api.mock.callCount(), 2);
});

test("重启请求断线时只发送一次", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => { throw new TypeError("offline"); });
  await assert.rejects(rebootNow(), TypeError);
  assert.equal(api.mock.callCount(), 1);
});
