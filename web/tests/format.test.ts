import { strict as assert } from "node:assert";
import { test } from "node:test";
import { clockDuration, duration, memory } from "../src/format.ts";

test("运行时间按秒, 分钟, 小时与天显示", () => {
  assert.equal(duration(59), "59 秒");
  assert.equal(duration(60), "1 分钟");
  assert.equal(duration(3600), "1 小时 0 分钟");
  assert.equal(duration(93784), "1 天 2 小时 3 分钟");
});

test("运行时钟补齐两位时分秒, 跨天后单列天数", () => {
  assert.equal(clockDuration(0), "00:00:00");
  assert.equal(clockDuration(11045), "03:04:05");
  assert.equal(clockDuration(86399), "23:59:59");
  assert.equal(clockDuration(86400), "1 天 00:00:00");
  assert.equal(clockDuration(183845), "2 天 03:04:05");
});

test("内存按 MiB 换算", () => {
  assert.equal(memory(1073741824), "1024 MiB");
  assert.equal(memory(0), "0 MiB");
});
