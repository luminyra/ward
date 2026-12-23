import assert from "node:assert/strict";
import { test } from "node:test";

import type { Event } from "./api.ts";
import { tally } from "./sign-ins.ts";

const e = (type: string, ipAddress = "") => ({ type, ipAddress, time: "", userAgent: "" }) as Event;

test("sign-ins are summed up by how they went", () => {
  assert.deepEqual(tally([e("signed_in", "a"), e("sign_in_failed", "b"), e("sign_in_failed", "b"), e("factor_rejected", "c"), e("passkey_added")]), {
    ok: 1,
    failed: [{ type: "sign_in_failed", count: 2 }, { type: "factor_rejected", count: 1 }],
    from: { address: "b", count: 2 },
  });
});

test("no address is named for one refusal, or for as many from elsewhere", () => {
  assert.equal(tally([e("sign_in_failed", "a")]).from, undefined);
  assert.equal(tally([e("sign_in_failed", "a"), e("sign_in_failed", "a"), e("sign_in_failed", "b"), e("sign_in_failed", "c")]).from, undefined);
  assert.equal(tally([]).ok, 0);
});
