import { strict as assert } from "node:assert";
import { test } from "node:test";
import { checkPlan, PlanCheckError, savePlan } from "../src/api/reboot.ts";
import { SessionError } from "../src/api/session.ts";

const plan = { enabled: true, time: "05:20", days: [7, 1] };
const saved = { ...plan, days: [1, 7], routerTime: "2026-12-20T09:10:11+08:00" };

test("保存超时后用独立的读取期限核对计划, 星期顺序变化仍可确认", async t => {
  const write = new AbortController();
  const read = new AbortController();
  const timeout = t.mock.method(AbortSignal, "timeout", (ms: number) => ms === 60_000 ? write.signal : read.signal);
  const api = t.mock.method(globalThis, "fetch", async (_: string, init: RequestInit) => {
    if (init.method === "PUT") {
      write.abort(new DOMException("timeout", "TimeoutError"));
      throw write.signal.reason;
    }
    return Response.json(saved);
  });
  assert.deepEqual(await savePlan(plan), saved);
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), [60_000, 15_000]);
  const requests = api.mock.calls.map(call => call.arguments[1]);
  assert.deepEqual(requests.map(req => req.method), ["PUT", "GET"]);
  assert.equal(requests[0].signal, write.signal);
  assert.equal(requests[1].signal, read.signal);
  assert.equal(requests[1].body, undefined);
});

test("读回的计划有差异或 cron 状态异常时保留实际结果供核对", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const fields of [
    { time: "05:21" }, { enabled: false }, { days: [1, 2] },
    { cronIssue: "stopped" }, { cronIssue: "pending" }, { cronIssue: "missing" },
  ]) {
    const actual = { ...saved, ...fields };
    api.mock.mockImplementation(async (_: string, init: RequestInit) =>
      init.method === "PUT" ? new Response(null, { status: 504 }) : Response.json(actual));
    await assert.rejects(savePlan(plan), (error: unknown) => {
      assert.ok(error instanceof PlanCheckError);
      assert.deepEqual(error.actual, actual);
      return true;
    });
    assert.deepEqual(api.mock.calls.map(call => call.arguments[1].method), ["PUT", "GET"]);
    api.mock.resetCalls();
  }
});

test("响应中断后核对失败提示重新核对, 会话失效时返回登录页", async t => {
  const api = t.mock.method(globalThis, "fetch", async (_: string, init: RequestInit) =>
    init.method === "PUT" ? new Response("{") : new Response(null, { status: 503 }));
  await assert.rejects(savePlan(plan), /暂时无法确认保存结果/);
  assert.deepEqual(api.mock.calls.map(call => call.arguments[1].method), ["PUT", "GET"]);
  api.mock.mockImplementation(async (_: string, init: RequestInit) => {
    if (init.method === "PUT") throw new TypeError("connection lost");
    return new Response(null, { status: 401 });
  });
  assert.equal(await savePlan(plan), null);
  assert.equal(await checkPlan(plan), null);
  assert.deepEqual(api.mock.calls.slice(2).map(call => call.arguments[1].method), ["PUT", "GET", "GET"]);
});

test("明确的保存错误保留原响应, 仅提交一次", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const status of [400, 409, 424, 500, 503]) {
    api.mock.mockImplementation(() => new Response(null, { status }));
    await assert.rejects(savePlan(plan), (e: unknown) => e instanceof SessionError && e.status === status);
    assert.equal(api.mock.callCount(), 1);
    api.mock.resetCalls();
  }
});
