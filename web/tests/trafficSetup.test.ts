import { strict as assert } from "node:assert";
import { test } from "node:test";
import { message, SessionError } from "../src/api/session.ts";
import { loadSetup, setupError, startSetup, type SetupStatus } from "../src/api/trafficSetup.ts";

const endpoint = "/api/session/traffic-setup";
const running: SetupStatus = { state: "running", reason: "" };

test("同源查询安装进度支持取消, 覆盖空闲, 运行中和已完成状态", async t => {
  const { signal } = new AbortController();
  const api = t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, endpoint);
    assert.equal(init.method, "GET");
    assert.equal(init.signal, signal);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.equal(init.body, undefined);
    return Response.json(running);
  });
  assert.deepEqual(await loadSetup(signal), running);
  for (const state of ["idle", "success"]) {
    api.mock.mockImplementation(() => Response.json({ state, reason: "" }));
    assert.deepEqual(await loadSetup(), { state, reason: "" });
  }
  assert.equal(setupError(""), "");
});

test("启动设置发送一次空 POST 并确认 202 接收", async t => {
  const api = t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, endpoint);
    assert.equal(init.method, "POST");
    assert.equal(init.referrerPolicy, "same-origin");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.body, undefined);
    assert.ok(init.signal instanceof AbortSignal);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.has("Content-Type"), false);
    return Response.json(running, { status: 202 });
  });
  assert.deepEqual(await startSetup(), running);
  assert.equal(api.mock.callCount(), 1);
  api.mock.mockImplementation(() => Response.json(running));
  await assert.rejects(startSetup(), SessionError);
  api.mock.mockImplementation(() => Response.json(running, { status: 202 }));
  await assert.rejects(loadSetup(), SessionError);
});

test("各安装失败原因使用本地提示, 省略服务端附带的详细日志", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const [reason, expected] of [
    ["install", /安装/], ["config", /保存流量统计.*配置/], ["start", /启动/], ["timeout", /超时/], ["unknown", /失败/],
  ] as const) {
    const status = { state: "failed", reason };
    api.mock.mockImplementation(() => Response.json({ ...status, detail: "internal" }));
    assert.deepEqual(await loadSetup(), status);
    assert.match(setupError(reason), expected);
  }
});

test("校验设置状态和错误代码, 拒绝未知值及原型字段", async t => {
  const api = t.mock.method(globalThis, "fetch");
  api.mock.mockImplementation(() => new Response("invalid JSON", { status: 202 }));
  await assert.rejects(startSetup(), err => err instanceof SessionError && err.status === 0);
  for (const data of [
    null, {}, { state: "failed" }, { state: "hidden", reason: "" },
    ...[null, [], "internal", "__proto__", "constructor"].map(reason => ({ state: "failed", reason })),
  ]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(loadSetup(), err => err instanceof SessionError && err.status === 0);
  }
});

test("启动和查询都处理过期会话, HTTP 错误保留状态码", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadSetup(), null);
  assert.equal(await startSetup(), null);
  api.mock.mockImplementation(() => new Response("internal", { status: 503 }));
  for (const call of [loadSetup, startSetup]) {
    await assert.rejects(call(), err => err instanceof SessionError
      && err.status === 503 && message(err) === "流量统计设置暂时不可用, 请稍后重试");
  }
});
