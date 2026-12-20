import { strict as assert } from "node:assert";
import type { Page } from "playwright";

export async function deviceAction(page: Page, name: string, method: "click" | "tap") {
  const trigger = page.locator(".device-summary").getByRole("button", { name: "更多", exact: true });
  const box = await trigger.boundingBox();
  assert.ok(box && box.width >= 40 && box.height >= 40);
  await trigger[method]();
  await page.getByRole("menuitem", { name, exact: true })[method]();
}
