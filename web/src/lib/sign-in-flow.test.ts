import assert from "node:assert/strict";
import { test } from "node:test";

import type { App } from "./api.ts";
import { poolsOf, waysOf } from "./sign-in-flow.ts";

const app = (appId: string, day: number, set: Partial<App> = {}) => ({ appId, name: appId, poolId: appId, createTime: `2026-01-0${day}T00:00:00Z`, signIn: ["password"], passkeyRpId: "", identityProviders: [], ...set }) as unknown as App;
const google = { id: "google", name: "Google", issuer: "https://accounts.google.com", clientId: "", kind: "oidc" };

test("the ways into an app are its own and its providers'", () => {
  assert.deepEqual(waysOf(app("a", 1, { signIn: ["code", "magic"], passkeyRpId: "a.b", identityProviders: [google] })).map((w) => [w.kind, w.name]), [["code", "code"], ["other", "magic"], ["passkey", ""], ["provider", "Google"]]);
});

test("apps that share users share a pool, named after the first", () => {
  const pools = poolsOf([app("later", 3, { poolId: "first", signIn: ["password", "code"] }), app("alone", 2), app("first", 1, { identityProviders: [google] })]);
  assert.deepEqual(pools.map((p) => [p.name, p.slot, p.apps.map((a) => a.appId)]), [["first", 0, ["first", "later"]], ["alone", 1, ["alone"]]]);
  assert.deepEqual(pools[0].ways.map((w) => [w.way.kind, w.apps.length]), [["password", 2], ["provider", 1], ["code", 1]]);
});

test("a pool keeps its color as apps are added, and the seventh has none", () => {
  const seven = Array.from({ length: 7 }, (_, i) => app(`a${i}`, i + 1));
  assert.deepEqual(poolsOf(seven).map((p) => p.slot), [0, 1, 2, 3, 4, 5, -1]);
});
