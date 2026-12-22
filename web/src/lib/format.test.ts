import assert from "node:assert/strict";
import { test } from "node:test";

import { formatIn, relative, time, when } from "./format.ts";

test("moments are written briefly, and a missing one as a dash", () => {
  const now = new Date("2026-03-01T12:00:00Z");
  assert.equal(time(undefined), "—");
  assert.equal(when(""), "—");
  assert.equal(when("nonsense"), "nonsense");
  assert.ok(!when("2026-03-01T11:59:00Z", now).includes("2026"));
  assert.ok(when("2024-03-01T11:59:00Z", now).includes("2024"));
});

test("relative picks the unit", () => {
  const now = Date.parse("2026-03-01T12:00:00Z");
  assert.match(relative("2026-03-01T11:59:30Z", now), /30/);
  assert.match(relative("2026-03-01T09:00:00Z", now), /3/);
  assert.match(relative("2026-02-19T12:00:00Z", now), /10/);
});

test("dates follow the console's language and keep the browser's region", () => {
  const now = new Date("2026-03-20T12:00:00");
  formatIn("zh", "en-US");
  assert.match(when("2026-03-01T09:30:00", now), /3月1日/);
  assert.match(relative("2026-03-20T11:58:00", now.getTime()), /分钟/);
  assert.match(time("2026-03-01T09:30:00"), /^2026\/3\/1/);
  formatIn("en", "en-GB");
  assert.match(when("2026-03-01T09:30:00", now), /1 Mar/);
  formatIn("en", "en-US");
  assert.match(when("2026-03-01T09:30:00", now), /Mar 1/);
});
