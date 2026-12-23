import assert from "node:assert/strict";
import { test } from "node:test";

import { eventTypes, takes } from "./webhook-flow.ts";

const taken = (...patterns: string[]) => eventTypes.filter((t) => takes({ eventTypes: patterns }, t));

test("a webhook takes what its patterns name", () => {
  assert.deepEqual(taken("user.created"), ["user.created"]);
  assert.deepEqual(taken("session.*"), ["session.ended", "session.push_tokens_changed"]);
  assert.deepEqual(taken("session.*", "session.ended").length, 2);
  assert.deepEqual(taken("*"), [...eventTypes]);
  assert.deepEqual(taken("users.*"), []);
});

test("a webhook without a pattern takes every event", () => {
  assert.deepEqual(taken(), [...eventTypes]);
});
