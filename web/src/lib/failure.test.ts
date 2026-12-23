import assert from "node:assert/strict";
import { test } from "node:test";

import { failureOf, saidBy } from "./failure.ts";

test("ward's own words are kept, a proxy's page is not", () => {
  assert.equal(saidBy('{"title":"Bad Request","detail":"用户名已被使用"}'), "用户名已被使用");
  assert.equal(saidBy('{"title":"Forbidden"}'), "Forbidden");
  assert.equal(saidBy("<html>502 Bad Gateway</html>"), undefined);
  assert.equal(saidBy(""), undefined);
  assert.equal(saidBy("null"), undefined);
});

test("a failure without ward's words is told by its kind", () => {
  assert.deepEqual([0, 502, 404].map(failureOf), ["network", "server", "refused"]);
});
