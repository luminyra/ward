import assert from "node:assert/strict";
import { test } from "node:test";

import { password, required, url, whole } from "./schemas.ts";

test("whole numbers are optional and bounded", () => {
  assert.equal(whole().parse(""), undefined);
  assert.equal(whole().parse(" 42 "), 42);
  assert.equal(whole(128).safeParse("129").success, false);
  assert.equal(whole().safeParse("1.5").success, false);
});

test("required text, URLs and passwords", () => {
  assert.equal(required.safeParse("  ").success, false);
  assert.equal(required.parse(" a "), "a");
  assert.equal(url.parse(""), "");
  assert.equal(url.safeParse("example.com").success, false);
  assert.equal(url.safeParse("https://example.com/hooks").success, true);
  assert.equal(password.safeParse("short").success, false);
});
