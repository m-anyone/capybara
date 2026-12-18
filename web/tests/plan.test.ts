import { strict as assert } from "node:assert";
import { test } from "node:test";
import { routerClock } from "../src/api/time.ts";
import { nextReboot, samePlan } from "../src/reboot/plan.ts";

test("按设备当地日期预览重启, 处理跨日和周日", () => {
  const plan = { enabled: true, time: "00:05", days: [7] };
  const clock = routerClock("2026-12-19T23:59:59+08:00", 1000);
  assert.equal(clock.toISOString(), "2026-12-20T00:00:00.000Z");
  assert.equal(nextReboot(plan, clock)?.toISOString(), "2026-12-20T00:05:00.000Z");
  assert.equal(nextReboot({ ...plan, enabled: false }, clock), null);
});

test("同一分钟的预览跳到下周, 跨年沿用路由器日期", () => {
  const plan = { enabled: true, time: "04:00", days: [4] };
  const clock = routerClock("2026-12-31T04:00:20-03:30", 0);
  assert.equal(nextReboot(plan, clock)?.toISOString(), "2027-01-07T04:00:00.000Z");
  assert.equal(nextReboot({ ...plan, days: [4, 5] }, clock)?.toISOString(), "2027-01-01T04:00:00.000Z");
});

test("比较计划时忽略星期的选择顺序", () => {
  const plan = { enabled: true, time: "04:00", days: [2, 5] };
  assert.ok(samePlan(plan, { ...plan, days: [5, 2] }));
  assert.ok(!samePlan(plan, { ...plan, days: [2] }));
  assert.ok(!samePlan(plan, { ...plan, enabled: false }));
  assert.ok(!samePlan(plan, { ...plan, time: "04:01" }));
});
