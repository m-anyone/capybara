import { strict as assert } from "node:assert";
import { test } from "node:test";
import { firmwareStatus } from "../src/api/firmware.ts";
import { SessionError } from "../src/api/session.ts";

const idle = { current: "25.12.1", state: "idle", needsSetup: false, revision: "a".repeat(32) };
const ready = { ...idle, latest: "25.12.2", state: "ready", size: 1024 };

test("读取固件状态使用同源 GET, 写入时仅提交指定操作与原状态版本", async t => {
  const writes: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/firmware");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    if (init.method === "GET") {
      assert.equal(init.body, undefined);
      return Response.json(idle);
    }
    assert.equal(init.method, "POST");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    writes.push(JSON.parse(init.body as string));
    return Response.json(ready, { status: 202 });
  });
  assert.deepEqual(await firmwareStatus(), idle);
  const actions = ["check", "setup", "download", "install"] as const;
  for (const action of actions) {
    const command = { action, expected: idle.revision, url: "https://example.org/", force: true, rootBytes: 42 };
    assert.deepEqual(await firmwareStatus(command), ready);
  }
  await assert.rejects(firmwareStatus({ action: "install", expected: "" }), SessionError);
  assert.deepEqual(writes, actions.map(action => ({ action, expected: idle.revision })));
});

test("固件状态校验版本和下载字节数, 接受系统不可用提示", async t => {
  const unsupported = { ...idle, state: "unsupported", current: "", reason: "请使用稳定版" };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(unsupported));
  assert.deepEqual(await firmwareStatus(), unsupported);
  for (const data of [null, {}, ...[
    { current: 1 }, { latest: "latest" }, { latest: undefined }, { latest: ready.current },
    { revision: "" }, { state: "unknown" }, { needsSetup: 1 }, { size: -1 }, { size: 0.1 }, { reason: {} },
  ].map(fields => ({ ...ready, ...fields }))]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(firmwareStatus(), SessionError);
  }
});

test("固件更新区分会话过期, 系统繁忙和待处理的更新或恢复任务", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  const command = { action: "install", expected: idle.revision } as const;
  assert.equal(await firmwareStatus(), null);
  assert.equal(await firmwareStatus(command), null);
  for (const [pending, hint] of [["", /系统繁忙/], ["recovery", /系统恢复/], ["update", /卡皮巴拉更新/]] as const) {
    api.mock.mockImplementation(() => new Response(null, { status: 423, headers: { "X-Capybara-Firmware-Pending": pending } }));
    await assert.rejects(firmwareStatus(command), hint);
  }
});

test("固件排队进度仅接受下载阶段的非负整数, 队首为零", async t => {
  const downloading = { ...ready, state: "downloading", size: 0 };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(downloading));
  for (const queueAhead of [0, 17]) {
    api.mock.mockImplementation(() => Response.json({ ...downloading, queueAhead }));
    assert.equal((await firmwareStatus())?.queueAhead, queueAhead);
  }
  for (const data of [{ ...ready, queueAhead: 0 },
    ...[-1, 1.5, "1", null, 2 ** 53].map(queueAhead => ({ ...downloading, queueAhead }))]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(firmwareStatus(), SessionError);
  }
});

test("升级目标容量由路由器提供, 仅接受正安全整数", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(ready));
  for (const rootBytes of [1, 229307 * 4096, Number.MAX_SAFE_INTEGER]) {
    api.mock.mockImplementation(() => Response.json({ ...ready, rootBytes }));
    assert.equal((await firmwareStatus())?.rootBytes, rootBytes);
  }
  for (const rootBytes of [0, -1, 1.5, null, "123", 2 ** 53]) {
    api.mock.mockImplementation(() => Response.json({ ...ready, rootBytes }));
    await assert.rejects(firmwareStatus(), SessionError);
  }
});
