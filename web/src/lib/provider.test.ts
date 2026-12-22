import assert from "node:assert/strict";
import { test } from "node:test";

import { providerRequest, valuesOf } from "./provider.ts";

test("a provider is sent with what its kind takes alone", () => {
  const google = { ...valuesOf(), clientId: "c", clientSecret: "s", teamId: "left over" };
  assert.deepEqual(providerRequest(google), { provider: { id: "google", name: "Google", issuer: "https://accounts.google.com", clientId: "c" }, clientSecret: "s" });
  const apple = { ...google, kind: "apple" as const, keyId: "k", teamId: "t", privateKey: "p" };
  assert.deepEqual(Object.keys(providerRequest(apple)), ["provider", "teamId", "keyId", "privateKey"]);
  const wechat = { ...valuesOf(), kind: "wechat" as const, mpAppId: "wx1", mpSecret: "s" };
  assert.deepEqual(providerRequest(wechat), { provider: { id: "google", name: "Google", kind: "wechat", wechat: { openAppId: "", mpAppId: "wx1", mpScope: "", signUp: false } }, wechatMpSecret: "s" });
});

test("editing keeps what ward tells and asks for the secret again", () => {
  const v = valuesOf({ id: "wx", name: "WeChat", issuer: "", clientId: "", kind: "wechat", wechat: { openAppId: "", mpAppId: "wx1", mpScope: "snsapi_base", signUp: true } });
  assert.equal(v.kind, "wechat");
  assert.equal(v.mpSecret, "");
  assert.deepEqual((providerRequest(v).provider as { wechat: unknown }).wechat, { openAppId: "", mpAppId: "wx1", mpScope: "snsapi_base", signUp: true });
  assert.equal(valuesOf({ id: "x", name: "X", issuer: "https://id.example.com", clientId: "c", kind: "oidc" }).kind, "oidc");
});
