import { strict as assert } from "node:assert";
import { test } from "node:test";
import { exportConfig, importConfig, previewConfig, type ConfigPreview } from "../src/api/config.ts";
import { message, SessionError } from "../src/api/session.ts";

const endpoint = "/api/session/config";
const preview: ConfigPreview = {
  revision: "a".repeat(32),
  hostname: "router-1", timezone: "Asia/Shanghai", port: 8080, hosts: 2, deviceNotes: 3,
  sessionTTLSeconds: 259200, rebootPlan: { enabled: true, days: [1, 7], time: "03:30" },
};
const json = '{\n  "format": "capybara", "version": 1\n}\n';
const file = new File([json], "settings.json", { type: "text/plain" });

test("同源导出保留配置版本及原始字节, 校验响应类型和空文件", async t => {
  const headers = { "Content-Type": "application/json; charset=utf-8" };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, endpoint);
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.equal(init.body, undefined);
    assert.deepEqual([...new Headers(init.headers)], []);
    return new Response(json, { headers });
  });
  const exported = await exportConfig();
  assert.ok(exported instanceof Blob);
  assert.equal(await exported.text(), json);
  api.mock.mockImplementation(() => new Response("<html>"));
  await assert.rejects(exportConfig(), SessionError);
  api.mock.mockImplementation(() => new Response("", { headers }));
  await assert.rejects(exportConfig(), SessionError);
});

test("卡皮巴拉配置导出只接受 4 MiB 以内的 JSON 文件", async t => {
  const limit = new Blob([new Uint8Array(4 * 1024 * 1024)], { type: "application/json" });
  const api = t.mock.method(globalThis, "fetch", async () => new Response(limit));
  assert.equal((await exportConfig())?.size, limit.size);
  api.mock.mockImplementation(() => new Response(new Blob([limit, " "], { type: "application/json" })));
  await assert.rejects(exportConfig(), err => err instanceof SessionError && err.status === 413);
  api.mock.mockImplementation(() => new Response(new Blob([json], { type: "application/octet-stream" })));
  await assert.rejects(exportConfig(), err => err instanceof SessionError && err.status === 0);
});

test("预检和导入提交同一个原始文件, 导入使用 120 秒超时, 仅 204 确认完成", async t => {
  const signal = new AbortController().signal;
  const timeout = t.mock.method(AbortSignal, "timeout", () => signal);
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, endpoint);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.equal(init.signal, signal);
    assert.equal(init.body, file);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    if (init.method === "POST") {
      assert.equal(headers.has("X-Capybara-Preview"), false);
      return Response.json(preview);
    }
    assert.equal(headers.get("X-Capybara-Preview"), preview.revision);
    assert.equal(init.method, "PUT");
    return new Response(null, { status: 204 });
  });
  assert.deepEqual(await previewConfig(file), preview);
  assert.equal(await importConfig(file, preview.revision), true);
  await assert.rejects(importConfig(file, ""), SessionError);
  assert.equal(api.mock.callCount(), 2);
  assert.deepEqual(timeout.mock.calls.at(-1)?.arguments, [120_000]);
  api.mock.mockImplementation(() => Response.json(preview));
  await assert.rejects(importConfig(file, preview.revision), SessionError);
});

test("配置预览要求有效端口, 导入后根据实际结果切换端口", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ ...preview, port: 9090 }));
  assert.deepEqual(await previewConfig(file), { ...preview, port: 9090 });
  for (const port of [undefined, 0, "9090", null, 65536, 1.5]) {
    api.mock.mockImplementation(() => Response.json({ ...preview, port }));
    await assert.rejects(previewConfig(file), SessionError);
  }
  for (const port of ["9090", "65536", "0", "9090, 80", "http://example.com/"]) {
    api.mock.mockImplementation(() => new Response(null, { status: 204, headers: { "X-Capybara-Port": port } }));
    if (port === "9090") assert.equal(await importConfig(file, preview.revision), 9090);
    else await assert.rejects(importConfig(file, preview.revision), SessionError);
  }
});

test("预检和导入都原样发送含重复键和异常编码的 Blob, 由服务端校验", async t => {
  const raw = new Blob(['{"version":1,"version":2}', new Uint8Array([0xff])]);
  const api = t.mock.method(globalThis, "fetch", async (_: string, init: RequestInit) => {
    assert.equal(init.body, raw);
    return new Response(null, { status: 400 });
  });
  await assert.rejects(previewConfig(raw), /配置文件内容无效/);
  await assert.rejects(importConfig(raw, preview.revision), /配置文件内容无效/);
  assert.equal(api.mock.callCount(), 2);
});

test("预检和导入接受 4 MiB, 超过上限在发送前拦截", async t => {
  const limit = new Blob([new Uint8Array(4 * 1024 * 1024)]);
  const oversized = new Blob([limit, "a"]);
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(preview));
  assert.deepEqual(await previewConfig(limit), preview);
  api.mock.mockImplementation(() => new Response(null, { status: 204 }));
  assert.equal(await importConfig(limit, preview.revision), true);
  for (const call of [previewConfig, (data: Blob) => importConfig(data, preview.revision)]) {
    await assert.rejects(call(oversized), err => err instanceof SessionError && err.status === 413);
  }
  assert.equal(api.mock.callCount(), 2);
});

test("预检摘要校验路由器名称, 时区, 记录数量, 会话闲置超时和重启计划", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response("invalid JSON"));
  await assert.rejects(previewConfig(file), SessionError);
  const minimum = { ...preview, timezone: "UTC", hosts: 0, deviceNotes: 0, sessionTTLSeconds: 60 };
  api.mock.mockImplementation(() => Response.json(minimum));
  assert.deepEqual(await previewConfig(file), minimum);
  for (const fields of [
    { revision: undefined }, { revision: "invalid" }, { hostname: null }, { hostname: "bad name" }, { timezone: "" }, { timezone: "UTC\n" },
    { hosts: 257 }, { hosts: -1 }, { deviceNotes: 0.5 }, { deviceNotes: "2" },
    { sessionTTLSeconds: undefined }, { sessionTTLSeconds: 59 }, { sessionTTLSeconds: 259201 }, { sessionTTLSeconds: 60.5 },
    { rebootPlan: null }, { rebootPlan: { ...preview.rebootPlan, days: [1, 1] } },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...preview, ...fields }));
    await assert.rejects(previewConfig(file), err => err instanceof SessionError && err.status === 0);
  }
});

test("配置迁移处理会话过期, 导入失败使用本地提示并保留状态码", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await exportConfig(), null);
  assert.equal(await previewConfig(file), null);
  assert.equal(await importConfig(file, preview.revision), null);
  for (const [status, expected] of [
    [400, /版本/], [409, /同名 DNS/], [412, /配置已变化.*重新预览/], [413, /4 MiB/], [422, /时区/], [423, /端口/],
    [500, /部分配置回滚失败.*重试恢复/], [503, /暂时无法执行/],
  ] as const) {
    api.mock.mockImplementation(() => new Response("internal detail", { status }));
    await assert.rejects(importConfig(file, preview.revision), err => {
      assert.ok(err instanceof SessionError);
      assert.equal(err.status, status);
      assert.match(message(err), expected);
      assert.doesNotMatch(message(err), /internal detail/);
      return true;
    });
  }
});
