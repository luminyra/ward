import assert from "node:assert/strict";
import { test } from "node:test";

import { serverURL } from "./server.ts";

test("serverURL keeps a server's path as a prefix", () => {
  const page = "https://console.example.com/";
  assert.equal(new URL("ward/v1/me", serverURL("https://ward.example.com", page)).href, "https://ward.example.com/ward/v1/me");
  assert.equal(new URL("ward/v1/me", serverURL("https://example.com/gw", page)).href, "https://example.com/gw/ward/v1/me");
  assert.equal(new URL("ward/v1/me", serverURL("/gw/", page)).href, "https://console.example.com/gw/ward/v1/me");
});
