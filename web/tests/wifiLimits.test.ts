import { strict as assert } from "node:assert";
import { test } from "node:test";
import { addWiFi, loadWiFi, updateWiFi, type WiFiNetwork } from "../src/api/wifi.ts";

const access = { internet: true, lan: false, admin: false };
const input = { radio: "radio0", ssid: "访客", encryption: "none" as const, ...access };
const limit = { download: 10_000_000, upload: 1 };
const clear = { download: 0, upload: 0 };
const network: WiFiNetwork = {
  ...input, id: "ap1", revision: "a".repeat(32), gateway: "192.168.240.1",
  canChangeBands: true, canToggle: true, disabled: false,
};

test("限速只提交双向整数, 编辑沿用原热点版本和权限, 取消时明确写入双向 0", async t => {
  const sent: unknown[] = [];
  const extra = { ...limit, unused: true };
  t.mock.method(globalThis, "fetch", async (_url: string, init: RequestInit) => {
    if (init.body) sent.push([init.method, JSON.parse(String(init.body))]);
    return Response.json({ radios: [], networks: [{ ...network, limit: extra }] });
  });
  const saved = (await loadWiFi())!.networks[0];
  assert.deepEqual(saved, { ...network, limit });
  await addWiFi({ ...input, limit: extra });
  await addWiFi({ ...input, limit: clear });
  await updateWiFi(network, { access: { ...access, limit: extra } });
  await updateWiFi(saved, { access: { ...access, admin: true, limit } });
  await updateWiFi(saved, { access: { ...access, limit: clear } });
  const expectedAccess = { ...access, gateway: network.gateway };
  const { id, revision, radio, ssid } = network;
  const ref = { id, revision, radio, ssid, expectedRadios: [radio] };
  assert.deepEqual(sent, [
    ["POST", { ...input, limit }],
    ["POST", input],
    ["PATCH", { ...ref, update: { access: { ...access, limit, expectedAccess } } }],
    ["PATCH", { ...ref, update: { access: { ...access, admin: true, expectedAccess } } }],
    ["PATCH", { ...ref, update: { access: { ...access, limit: clear, expectedAccess } } }],
  ]);
});

test("WiFi 限速校验双向速率和范围, 拦截异常请求及响应", async t => {
  const api = t.mock.method(globalThis, "fetch");
  const invalid = [null, { download: 1 }, { ...limit, download: -1 }, { ...limit, upload: 0.1 },
    { ...limit, upload: "1" }, { ...limit, download: 10_000_001 }];
  for (const limit of invalid) {
    const bad = limit as { upload: number; download: number };
    await assert.rejects(addWiFi({ ...input, limit: bad }), { status: 400 });
    await assert.rejects(updateWiFi(network, { access: { ...access, limit: bad } }), { status: 400 });
  }
  assert.equal(api.mock.callCount(), 0);
  for (const limit of invalid) {
    api.mock.mockImplementation(() => Response.json({ radios: [], networks: [{ ...network, limit }] }));
    await assert.rejects(loadWiFi(), { status: 0 });
  }
});
