import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter, session } from "./router.ts";

test("状态趋势按实际刷新时间推进, 共用网速刻度, 缺失读数只断开对应曲线", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ reducedMotion: "reduce", locale: "zh-CN" });
  page.setDefaultTimeout(5000);
  await page.clock.install({ time: new Date("2026-12-20T12:00:00Z") });
  await page.clock.pauseAt(new Date("2026-12-20T12:01:00Z"));
  await openRouter(page);

  const { system } = session;
  const cpu = page.getByRole("meter", { name: "CPU 使用率" });
  await cpu.waitFor();
  await page.getByText("最近 60 秒").waitFor();
  const lines = (key: string) => page.locator(`.status-trend [data-series="${key}"] path[stroke]`);
  // 将线段宽度换算成秒, 检查首个点靠右, 后续读数按实际经过时间展开.
  const seconds = (key: string) => lines(key).evaluateAll(paths => paths.map(path => {
    const svg = (path as SVGPathElement).ownerSVGElement!;
    return Math.round(60 * path.getBoundingClientRect().width / svg.getBoundingClientRect().width);
  }));
  assert.deepEqual(await seconds("cpu"), [0]);
  async function sample(cpuUsage: number, download: number, upload: number, elapsed = 5000) {
    const wan = { ...system.wan, rate: { download, upload } };
    await page.route("**/api/session", route => route.fulfill({ json: {
      ...session, system: { ...system, cpuUsage, wan },
    } }), { times: 1 });
    await page.clock.fastForward(elapsed);
    await cpu.getByText(cpuUsage + "%", { exact: true }).waitFor();
  }

  await sample(0, 2 ** 24, 2 ** 23);
  for (const key of ["cpu", "memory", "download", "upload"]) assert.deepEqual(await seconds(key), [5]);
  const height = (key: string) => page.locator(`.status-trend [data-series="${key}"] circle`).evaluate(circle => {
    const svg = (circle as SVGCircleElement).ownerSVGElement!;
    return Math.round(100 * (1 - Number(circle.getAttribute("cy")) / svg.viewBox.baseVal.height));
  });
  assert.equal(await height("download"), 100);
  assert.equal(await height("upload"), 50);
  assert.equal(await height("cpu"), 0);
  assert.equal(await height("memory"), 28);

  await sample(10, -1, 0);
  await sample(20, 0, 1024);
  assert.deepEqual(await seconds("download"), [5, 0]);
  assert.deepEqual(await seconds("upload"), [15]);
  await sample(30, 0, 0, 20_000);
  assert.deepEqual(await seconds("cpu"), [0]);
  assert.deepEqual(await seconds("upload"), [0]);
});
