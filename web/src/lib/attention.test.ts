import assert from "node:assert/strict";
import { test } from "node:test";

import type { App } from "./api.ts";
import { hints } from "./attention.ts";
import { lines, splitList } from "./lines.ts";
import { eventTone } from "./tone.ts";

const app = (set: Partial<App>) => ({ redirectUris: [], allowedOrigins: [], signUp: ["email"], signIn: ["password"], ...set }) as unknown as App;

test("an app that nothing can sign in to is pointed out", () => {
  assert.deepEqual(hints(app({})), ["no_client"]);
  assert.deepEqual(hints(app({ redirectUris: ["https://app.example.com/"] })), []);
  assert.deepEqual(hints(app({ allowedOrigins: ["https://app.example.com"] })), []);
});

test("plain http is fine on this machine only", () => {
  assert.deepEqual(hints(app({ redirectUris: ["http://localhost:3000/", "http://127.0.0.1:1/", "http://[::1]:1/", "com.example.app:/callback"] })), []);
  assert.deepEqual(hints(app({ allowedOrigins: ["http://app.example.com"] })), ["insecure_url"]);
  assert.deepEqual(hints(app({ redirectUris: ["http://localhost.example.com/"] })), ["insecure_url"]);
});

test("signing up a phone needs codes", () => {
  assert.deepEqual(hints(app({ allowedOrigins: ["https://a.b"], signUp: ["phone"] })), ["phone_without_code"]);
  assert.deepEqual(hints(app({ allowedOrigins: ["https://a.b"], signUp: ["phone"], signIn: ["code"] })), []);
});

test("lists are read as typed", () => {
  assert.deepEqual(lines(" https://a.b \n\nhttps://c.d https://a.b"), ["https://a.b", "https://c.d"]);
  assert.deepEqual(splitList("a, b  c,"), ["a", "b", "c"]);
});

test("events read by what they mean", () => {
  assert.equal(eventTone("sign_in_failed"), "bad");
  assert.equal(eventTone("token_reused"), "bad");
  assert.equal(eventTone("passkey_removed"), "warn");
  assert.equal(eventTone("totp_disabled"), "warn");
  assert.equal(eventTone("signed_in"), "ok");
  assert.equal(eventTone("identity_linked"), "ok");
  assert.equal(eventTone("something_new"), "off");
});
