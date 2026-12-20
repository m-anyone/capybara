import { strict as assert } from "node:assert";
import { test } from "node:test";
import { SessionError } from "../src/api/session.ts";
import { loadSettings, savePort } from "../src/api/settings.ts";

test("同源读取实际运行端口和启动参数覆盖, 保存同时核对原端口和生效值", async t => {
  const signal = new AbortController().signal;
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/settings");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    if (init.method === "GET") {
      assert.equal(init.signal, signal);
      return Response.json({ port: 8080, fixed: true });
    }
    assert.equal(init.method, "PUT");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(init.body as string), { port: 65535, expectedPort: 8080 });
    return Response.json({ port: 65535, fixed: false });
  });
  assert.deepEqual(await loadSettings(signal), { port: 8080, fixed: true });
  assert.deepEqual(await savePort(65535, 8080), { port: 65535, fixed: false });
  api.mock.mockImplementation(() => Response.json({ port: 8080, fixed: false }));
  await assert.rejects(savePort(9090, 8080), SessionError);
});

test("拦截无效端口和异常响应, 处理会话过期, 固定端口和占用错误", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  for (const port of [0, -1, 2.5, 65536, NaN]) await assert.rejects(savePort(port, 8080), SessionError);
  await assert.rejects(savePort(9090, 0), SessionError);
  assert.equal(api.mock.callCount(), 0);
  assert.equal(await loadSettings(), null);
  assert.equal(await savePort(9090, 8080), null);
  for (const data of [null, {}, { port: "9090", fixed: false }, { port: -1, fixed: true }, { port: 80, fixed: 0 }]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(loadSettings(), SessionError);
  }
  for (const [status, reason] of [[400, /浏览器/], [409, /占用/], [412, /运行端口已变化.*重新加载/], [422, /-listen/], [503, /防火墙/]] as const) {
    api.mock.mockImplementation(() => new Response("internal", { status }));
    await assert.rejects(savePort(9090, 8080), reason);
  }
});
