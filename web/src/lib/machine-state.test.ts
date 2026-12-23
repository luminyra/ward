import assert from "node:assert/strict";
import { test } from "node:test";

import type { Machine } from "./api.ts";
import { lastKey, machineState } from "./machine-state.ts";

const now = Date.parse("2026-12-24T00:00:00Z");
const key = (days?: number) => ({ keyId: String(days), ...(days === undefined ? {} : { expireTime: new Date(now + days * 86_400_000).toISOString() }) });
const machine = (keys: object[], disabled = false) => ({ keys, disabled }) as unknown as Machine;

test("a machine stands as its longest-lasting key does", () => {
  assert.equal(machineState(machine([key(-1), key(90)]), now), "ok");
  assert.equal(machineState(machine([key()]), now), "ok");
  assert.equal(machineState(machine([key(-1), key(9)]), now), "expiring");
  assert.equal(machineState(machine([key(-1)]), now), "expired");
  assert.equal(machineState(machine([]), now), "noKey");
  assert.equal(machineState(machine([key()], true), now), "disabled");
});

test("the last key is the one without an end, or else the latest", () => {
  assert.equal(lastKey(machine([key(3), key(), key(90)]))?.keyId, "undefined");
  assert.equal(lastKey(machine([key(3), key(90)]))?.keyId, "90");
  assert.equal(lastKey(machine([])), undefined);
});
