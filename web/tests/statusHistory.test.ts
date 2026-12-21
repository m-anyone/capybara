import { strict as assert } from "node:assert";
import { test } from "node:test";
import type { Session } from "../src/api/session.ts";
import { append, type Point } from "../src/status/history.ts";

const system: Session["system"] = {
  hostname: "OpenWrt", model: "Test", version: "25.12", kernel: "6.12", target: "armsr/armv8",
  uptime: 120, cpuUsage: 12.5, memoryTotal: 1024, memoryFree: 512, memoryAvailable: 768,
  lan: { up: true, address: "192.168.1.1", protocol: "static", device: "br-lan", uptime: 115 },
  wan: { up: true, address: "10.1.2.3", protocol: "dhcp", device: "eth1", uptime: 110,
    rate: { download: 1024, upload: 32.5 } },
};

test("保留最近 60 秒的实际采样时间, 同一时刻用新值替换", () => {
  let history: Point[] = [];
  for (let time = 0; time <= 75_000; time += 5_000) history = append(history, system, time);
  assert.equal(history.length, 13);
  assert.equal(history[0].time, 15_000);
  const updated = append(history, { ...system, cpuUsage: 100 }, 75_000);
  assert.equal(updated.length, 13);
  assert.equal(updated.at(-1)?.cpu, 100);
  assert.equal(history.at(-1)?.cpu, 12.5);
  assert.equal(append(updated, system, 75_001)[0].time, 20_000);
});

test("暂停超过 15 秒, 时钟回退或路由器重启时重新采样", () => {
  const history = append([], system, 1000);
  assert.equal(append(history, system, 16_000).length, 2);
  assert.deepEqual(append(history, system, 16_001), append([], system, 16_001));
  assert.deepEqual(append(history, system, 999), append([], system, 999));
  const rebooted = { ...system, uptime: 1 };
  assert.deepEqual(append(history, rebooted, 6000), append([], rebooted, 6000));
});

test("独立处理缺失, 越界和空闲读数, 内存按可用容量计算", () => {
  const history = append([], system, 0);
  const missing = append(history, {
    ...system, cpuUsage: undefined, memoryAvailable: 0,
    wan: { ...system.wan, rate: { download: -1, upload: 0 } },
  }, 5000);
  const restored = append(missing, {
    ...system, cpuUsage: 0, memoryAvailable: 1024,
    wan: { ...system.wan, rate: { download: 0, upload: Infinity } },
  }, 10_000);
  assert.deepEqual(restored.map(p => [p.cpu, p.memory, p.download, p.upload]), [
    [12.5, 25, 1024, 32.5], [undefined, 100, undefined, 0], [0, 0, 0, undefined],
  ]);
  for (const patch of [
    { cpuUsage: NaN, memoryTotal: 0 }, { cpuUsage: 101, memoryAvailable: 1025 },
    { cpuUsage: -1, memoryAvailable: -1 },
  ]) {
    const [point] = append([], { ...system, ...patch }, 0);
    assert.equal(point.cpu, undefined);
    assert.equal(point.memory, undefined);
  }
});

test("WAN 离线, 接口变化或连接时长回退时只清除旧网速", () => {
  const history = append([], system, 0);
  for (const patch of [{ up: false }, { device: "pppoe-wan" }, { uptime: 1 }]) {
    const wan = { ...system.wan, ...patch };
    const [previous, current] = append(history, { ...system, wan }, 5000);
    assert.deepEqual(previous, { ...history[0], download: undefined, upload: undefined });
    assert.deepEqual([current.download, current.upload], wan.up ? [1024, 32.5] : [undefined, undefined]);
    assert.equal(history[0].download, 1024);
  }
});
