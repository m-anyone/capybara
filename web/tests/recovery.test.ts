import { strict as assert } from "node:assert";
import { test } from "node:test";
import { exportConfig, importConfig, previewConfig } from "../src/api/config.ts";
import { loadRecovery, retryRecovery } from "../src/api/recovery.ts";
import { SessionError } from "../src/api/session.ts";

const revision = "a".repeat(32);
const pending = { id: "import", state: "waiting", steps: ["hosts", "hostname", "timezone", "reboot"] };
const signal = new AbortController().signal;

test("恢复状态和手动重试使用同源接口, 提交指定任务和原版本", async t => {
  const snapshot = { revision, tasks: [
    pending, { id: "wifi", state: "blocked" }, { id: "timezone", state: "running" },
    ...["limits", "reboot", "archive", "update"].map(id => ({ id, state: "waiting" })),
  ] };
  const done = { revision: "b".repeat(32), tasks: [] };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/recovery");
    assert.equal(init.signal, signal);
    assert.equal(init.mode, "same-origin");
    if (init.method === "GET") {
      assert.equal(init.body, undefined);
      return Response.json(snapshot);
    }
    assert.equal(init.method, "POST");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { id: "import", expected: revision });
    return Response.json(done, { status: 202 });
  });
  assert.deepEqual(await loadRecovery(signal), snapshot);
  await assert.rejects(retryRecovery("import", "stale", signal), SessionError);
  await assert.rejects(retryRecovery("unknown" as "import", revision, signal), SessionError);
  assert.deepEqual(await retryRecovery("import", revision, signal), done);
  assert.equal(api.mock.callCount(), 2);
});

test("恢复状态要求有效版本和完整的任务列表, 识别登录过期、任务冲突及系统忙", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadRecovery(signal), null);
  assert.equal(await retryRecovery("wifi", revision, signal), null);
  for (const data of [
    null, { revision: "bad", tasks: [] }, { revision }, { revision, tasks: null },
    ...[[null], [pending, pending], [{ ...pending, id: "limits" }], [{ ...pending, state: "done" }],
      [{ ...pending, steps: ["hosts", "hosts"] }], [{ ...pending, steps: ["invalid"] }],
      [{ id: "invalid", state: "waiting" }]].map(tasks => ({ revision, tasks })),
  ]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(loadRecovery(signal), /恢复状态响应异常/);
  }
  api.mock.mockImplementation(() => new Response(null, { status: 412 }));
  await assert.rejects(retryRecovery("archive", revision, signal), /恢复状态已变化/);
  api.mock.mockImplementation(() => new Response(null, { status: 503 }));
  await assert.rejects(retryRecovery("reboot", revision, signal), /系统繁忙/);
});

test("导出、预览和导入共用待恢复提示, 保留请求编号并区分普通忙碌响应", async t => {
  const headers = { "X-Capybara-Import-Pending": "1", "X-Request-ID": "9876543210abcdef" };
  const api = t.mock.method(globalThis, "fetch", async () => new Response("internal", { status: 503, headers }));
  const file = new Blob(["{}"]);
  for (const transfer of [exportConfig, () => previewConfig(file), () => importConfig(file, revision)]) {
    await assert.rejects(transfer(), err => err instanceof SessionError && err.action === "pendingImport" &&
      /配置导入仍待恢复.*9876543210abcdef/.test(err.message));
  }
  api.mock.mockImplementation(() => new Response(null, { status: 503 }));
  await assert.rejects(exportConfig(), /暂时无法执行配置迁移/);
});
