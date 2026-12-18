import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadPowerHistory, runningSeconds } from "../src/api/power.ts";
import { message, SessionError } from "../src/api/session.ts";

const current = { started: "2026-12-18T09:00:00+08:00", stopped: null, current: true };
const ended = { started: "2026-11-01T01:30:00-04:00", stopped: "2026-11-01T01:30:00-05:00", current: false };

test("同源读取最近开关机记录并保留路由器的时间偏移", async t => {
  const { signal } = new AbortController();
  const history = [current, ended, { ...ended, stopped: null }];
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/session/power-history");
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    assert.equal(init.signal, signal);
    assert.equal(init.body, undefined);
    return Response.json({ history });
  });
  assert.deepEqual(await loadPowerHistory(signal), history);
});

test("运行时长按绝对时间计算, 区分本次开机, 未记录关机与时钟回退", () => {
  const now = Date.parse("2026-12-19T09:01:02+08:00");
  assert.equal(runningSeconds(current, now), 86462);
  assert.equal(runningSeconds(ended, now), 3600);
  assert.equal(runningSeconds({ ...ended, stopped: null }, now), null);
  assert.equal(runningSeconds({ ...ended, stopped: ended.started }, now), 0);
  assert.equal(runningSeconds(current, now - 90000000), null);
});

test("处理空历史和十条记录上限, 校验开关机时间与当前标记", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ history: [] }));
  assert.deepEqual(await loadPowerHistory(), []);
  const ten = Array(10).fill(ended);
  api.mock.mockImplementation(() => Response.json({ history: ten }));
  assert.deepEqual(await loadPowerHistory(), ten);
  for (const history of [null, [null], [...ten, ended], [{ ...ended, started: "2026-11-01T09:00:00" }],
    [{ ...ended, stopped: "bad" }], [{ ...current, current: 1 }], [{ ...current, stopped: undefined }]]) {
    api.mock.mockImplementation(() => Response.json({ history }));
    await assert.rejects(loadPowerHistory(), SessionError);
  }
});

test("开关机记录处理登录过期和读取失败", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadPowerHistory(), null);
  api.mock.mockImplementation(() => new Response("internal detail", { status: 503 }));
  await assert.rejects(loadPowerHistory(), error => message(error) === "开关机记录加载失败, 请稍后重试");
});
