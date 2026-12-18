import { test } from "node:test";
import assert from "node:assert/strict";
import { nextAccess, permissions } from "../src/wifi/access.ts";
import { initialInput, toggleBand, bandIDs } from "../src/wifi/bands.ts";
import { bandName, radioName } from "../src/wifi/labels.ts";
import { simulateWiFi } from "../dev/wifiSimulation.ts";

const radios = ["2g", "5g", "5g", "6g"].map((band, i) => ({ band, id: "r" + i, disabled: i === 1 }));

test("频段选择优先已启用设备, 同频替换, 双频可切单频", () => {
  const initial = initialInput(radios);
  assert.deepEqual(bandIDs(initial), ["r0", "r2"]);
  assert.equal(initial.lan, false);
  assert.equal(initial.admin, false);
  assert.equal(initial.internet, true);
  const swapped = toggleBand(radios, initial, radios[1]);
  assert.deepEqual(bandIDs(swapped), ["r0", "r1"]);
  const high = toggleBand(radios, swapped, radios[0]);
  assert.deepEqual(bandIDs(high), ["r1"]);
  assert.deepEqual(bandIDs(toggleBand(radios, high, radios[1])), []);
  assert.deepEqual(bandIDs(toggleBand(radios, initial, radios[3])), ["r3"]);
  assert.equal(initialInput([radios[3]]).encryption, "sae");
  assert.equal(radioName(radios[1], radios), "5 GHz · r1");
  assert.equal(radioName(radios[0], radios), "2.4 GHz");
});

test("双频展示与单次开关仅修改目标权限, 迁移时关闭管理页和有线 LAN", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  const network = config.networks[0];
  assert.equal(bandName(network, config.radios), "2.4 GHz + 5 GHz");
  for (const item of permissions) {
    const changed = nextAccess(network, item.key);
    for (const { key } of permissions) {
      assert.equal(changed[key], key === item.key ? !network[key] : network[key]);
    }
  }
  const isolated = nextAccess(network, "isolate");
  assert.equal(isolated.internet, network.internet);
  assert.equal(isolated.lan, false);
  assert.equal(isolated.admin, false);
});
