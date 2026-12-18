import { strict as assert } from "node:assert";
import { test } from "node:test";
import { message, SessionError } from "../src/api/session.ts";
import { loadTimezones, setTimezone } from "../src/api/timezone.ts";

const original = {
  current: "UTC",
  zones: ["UTC", "Asia/Shanghai", "America/New York"],
  routerTime: "2026-12-18T06:21:09Z",
};
const changed = { ...original, current: "Asia/Shanghai", routerTime: "2026-12-18T14:21:09+08:00" };

test("同源读取时区可取消, 保存只提交 zone 并使用路由器返回的最新时间", async t => {
  const { signal } = new AbortController();
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/session/timezone");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    if (init.method === "GET") {
      assert.equal(init.signal, signal);
      assert.equal(init.body, undefined);
      return Response.json(original);
    }
    assert.equal(init.method, "PUT");
    assert.ok(init.signal instanceof AbortSignal);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("Content-Type"), "application/json");
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { zone: changed.current });
    return Response.json(changed);
  });
  assert.deepEqual(await loadTimezones(signal), original);
  assert.deepEqual(await setTimezone(changed.current), changed);
});

test("时区名称为空或含控制字符时本地拦截", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const zone of ["", "  ", " UTC", "UTC\n", "Asia/\0Shanghai", "Asia/\tShanghai"]) {
    await assert.rejects(setTimezone(zone), /时区无效/);
  }
  assert.equal(api.mock.callCount(), 0);
});

test("响应需要有效的时区名称, 时区列表与带偏移的路由器时间", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const fields of [
    { current: null }, { current: "" }, { zones: [] }, { zones: [123] }, { zones: [""] }, { zones: "UTC" },
    { routerTime: null }, { routerTime: "2026-12-18T14:21:09" }, { routerTime: "2026-12-18T14:21:09+24:00" },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...original, ...fields }));
    await assert.rejects(loadTimezones(), SessionError);
    await assert.rejects(setTimezone("UTC"), SessionError);
  }
});

test("时区操作处理会话过期, 无效选项与服务异常", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadTimezones(), null);
  assert.equal(await setTimezone("UTC"), null);
  api.mock.mockImplementation(() => new Response("server detail", { status: 400 }));
  await assert.rejects(setTimezone("Bad/Zone"), /时区无效/);
  api.mock.mockImplementation(() => new Response("server detail", { status: 503 }));
  await assert.rejects(loadTimezones(), error => message(error) === "时区加载失败, 请稍后重试");
  await assert.rejects(setTimezone("UTC"), error => message(error) === "时区保存失败, 请稍后重试");
});
