/*
 * Builds the console and opens it on the made-up data of look/, and ward's real login pages
 * with it, which need Go: every page in both languages and schemes, at three
 * widths, through axe; what goes with a sign-in from the login page to the
 * console; the login page without a script; and a walk by the keyboard.
 *
 *   pnpm exec playwright install chromium && pnpm test:browser
 */
import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { type Browser, type BrowserContextOptions, chromium, type Page } from "playwright";
import { build, preview, type PreviewServer } from "vite";

import { tls } from "./tls.ts";

const axe = await readFile(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const consoleApp = "77617264-0000-8000-8000-636f6e736f6c";
const user = "01a2a202-8db2-72e1-b280-002527dc3780";
const machine = "machine_01a2a202-c074-7560-9414-be91";
const app = `apps/${shop}`;
const pages = ["", "apps", `${app}/users`, `${app}/users/${user}`, `${app}/organizations`, `${app}/organizations/org_1`, `${app}/machines`, `${app}/machines/${machine}`, `${app}/sign-in`, `${app}/providers`, `${app}/mail`, `${app}/webhooks`, `${app}/keys`, `${app}/settings`, "me", "nowhere"];
const looks = [
  { locale: "en-US", colorScheme: "light", viewport: { width: 1440, height: 900 } },
  { locale: "zh-CN", colorScheme: "light", viewport: { width: 1024, height: 768 } },
  { locale: "zh-CN", colorScheme: "dark", viewport: { width: 390, height: 844 } },
  { locale: "en-US", colorScheme: "dark", viewport: { width: 1440, height: 900 } },
] satisfies BrowserContextOptions[];
type Look = Omit<BrowserContextOptions, "viewport"> & { viewport?: { width: number; height: number } };

let browser: Browser;
let server: PreviewServer;
let base: string;
let secure: Awaited<ReturnType<typeof tls>>;
let dist: string;
before(async () => {
  const configFile = path.join(import.meta.dirname, "../look/vite.config.ts");
  dist = await mkdtemp(path.join(tmpdir(), "ward-look-"));
  const options = { configFile, logLevel: "error", build: { outDir: dist, emptyOutDir: true, reportCompressedSize: false } } as const;
  await build(options);
  [browser, server] = await Promise.all([chromium.launch({ args: ["--host-resolver-rules=MAP *.look.test 127.0.0.1"] }), preview({ ...options, preview: { port: 0 } })]);
  base = `http://127.0.0.1:${(server.httpServer.address() as { port: number }).port}`;
  secure = await tls((server.httpServer.address() as { port: number }).port, dist);
  // The first request waits for Go to compile the login pages.
  const started = await (await fetch(`${base}/oauth2/login`)).text();
  assert.match(started, /formaction/, "ward's login pages are there");
});
after(async () => {
  await browser.close();
  secure.close();
  await server.close();
  await rm(dist, { recursive: true });
});

// open is a new browser at an address of the preview, with what went wrong.
async function open(address: string, look: Look = {}, signedIn = !address.startsWith("/oauth2/"), state = "") {
  const context = await browser.newContext({ locale: "en-US", reducedMotion: "reduce", ...look });
  if (state) await context.addCookies([{ name: "look", value: state, url: base }]);
  const page = await context.newPage();
  const problems: string[] = [];
  page.on("console", (m) => m.type() === "error" && !/status of [45]/.test(m.text()) && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(e.message));
  if (signedIn) await page.addInitScript((client_id) => sessionStorage.setItem("ward.session", JSON.stringify({ access_token: "look", id_token: "a.b.c", expires_at: Date.now() + 8e7, issuer: location.origin, client_id })), consoleApp);
  await page.goto(base + address);
  // The heading of the page itself: what stands in for it while it loads is a status.
  // What never comes keeps that, inside the console.
  await page.locator(state === "slow" ? "[data-slot=sidebar-wrapper] h1" : "h1:not([role=status] *)").first().waitFor({ state: "attached" });
  return { page, problems, close: () => context.close() };
}

// audit is what axe finds wrong on the page, or in one part of it.
async function audit(page: Page, part?: string): Promise<string[]> {
  await page.waitForLoadState("networkidle");
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  await page.evaluate(axe);
  return page.evaluate(async (part) => {
    // @ts-expect-error axe is a global of the script above.
    const { violations } = await axe.run(part ?? document, {
      runOnly: ["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa", "best-practice"],
      rules: { "target-size": { enabled: false }, region: { enabled: !document.querySelector("[role=menu],[role=listbox],[data-sonner-toast]") } },
    });
    // Scrolled out of sight in a dialog, a link to a page, whose address begins
    // with a hash, is taken for a skip link.
    const route = (v: { id: string }, n: { html: string }) => v.id === "skip-link" && /href="[^"]*#\//.test(n.html);
    return violations.flatMap((v: { id: string; nodes: { target: string[]; html: string; failureSummary: string }[] }) => v.nodes.filter((n) => !route(v, n)).map((n) => `${v.id} ${n.target}: ${n.failureSummary.split("\n")[1]}`));
  }, part);
}

async function sound({ page, problems }: { page: Page; problems: string[] }) {
  // An address of a record opens it over its list.
  if (/#\/(?:apps\/[^/]+\/)?(users|organizations|machines)\/[^/?]/.test(page.url())) await page.locator("[data-slot=record]").waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "nothing runs off the side");
  assert.equal(await page.locator("h1").count(), 1, "one h1");
  assert.deepEqual(await audit(page), []);
  assert.deepEqual(problems, []);
}

const request = (extra: Record<string, string> = {}, client = consoleApp) =>
  new URLSearchParams({ client_id: client, redirect_uri: client === shop ? "https://shop.example.com/callback" : `${base}/`, response_type: "code", scope: "openid", state: "a state", nonce: "a nonce", code_challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", code_challenge_method: "S256", ...extra });
const login = (extra?: Record<string, string>, client?: string) => `/oauth2/login?${request(extra, client)}`;
const press = (page: Page, action: string) => page.locator(`main button[name=action][value=${action}]`).click();

// The steps of the login pages, each from a new browser.
const steps: Record<string, { at: () => string; act?: (page: Page) => Promise<void> }> = {
  "sign in": { at: () => login() },
  "sign in to an app of many ways": { at: () => login({}, shop) },
  "a wrong password": { at: () => login(), act: async (p) => { await p.fill("[name=identifier]", "ada"); await p.fill("[name=password]", "wrong"); await press(p, "password"); await p.locator("#error:not(:empty)").waitFor(); } },
  "a code": { at: () => login({}, shop), act: async (p) => { await p.fill("[name=identifier]", "ada@example.com"); await press(p, "send_code"); await p.locator("[name=code]").waitFor(); } },
  "a second factor": { at: () => login(), act: async (p) => { await p.fill("[name=identifier]", "2fa"); await p.fill("[name=password]", "x"); await press(p, "password"); await p.locator("[name=code]").waitFor(); } },
  "a password of one's own": { at: () => login(), act: async (p) => { await p.fill("[name=identifier]", "temporary"); await p.fill("[name=password]", "x"); await press(p, "password"); await p.locator("[name=repeat_password]").waitFor(); } },
  "sign up": { at: () => `/oauth2/signup?${request({}, shop)}` },
  "forgot": { at: () => `/oauth2/forgot-password?${request()}` },
  "a reset link": { at: () => `/oauth2/reset-password?client_id=${consoleApp}&token=t` },
  "an expired link": { at: () => `/oauth2/reset-password?client_id=${consoleApp}&token=expired`, act: async (p) => { await p.fill("[name=password]", "x"); await p.fill("[name=repeat_password]", "x"); await p.locator("main button").click(); await p.locator("#error:not(:empty)").waitFor(); } },
  "verify": { at: () => `/oauth2/verify-email?client_id=${consoleApp}&token=t` },
  "a new address": { at: () => `/oauth2/confirm-email?client_id=${consoleApp}&token=t` },
  "signed out": { at: () => `/oauth2/logout?client_id=${shop}` },
  "a request that is none": { at: () => "/oauth2/login?client_id=none" },
};

for (const look of looks) {
  describe(`${look.locale} ${look.colorScheme} ${look.viewport.width}`, { concurrency: 4 }, () => {
    for (const address of pages) {
      test(`/${address}`, async () => {
        const opened = await open(`/#/${address}`, look);
        await sound(opened);
        await opened.close();
      });
    }
    for (const [name, { at, act }] of Object.entries(steps)) {
      test(`login: ${name}`, async () => {
        const opened = await open(at(), look);
        await act?.(opened.page);
        assert.equal(await opened.page.locator("html").getAttribute("lang"), look.locale === "zh-CN" ? "zh-CN" : "en");
        await sound(opened);
        await opened.close();
      });
    }
    for (const state of ["empty", "error", "slow", "denied"]) {
      test(`when the API is ${state}`, async () => {
        for (const address of state === "denied" ? [""] : ["", `${app}/users`, `${app}/users/${user}`]) {
          const opened = await open(`/#/${address}`, look, true, state);
          await opened.page.waitForTimeout(state === "error" ? 1500 : 200);
          assert.deepEqual(await opened.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
          assert.equal(await opened.page.locator("h1").count(), 1, "one h1");
          if (state !== "slow") await sound(opened);
          await opened.close();
        }
      });
    }
  });
}

describe("from the row of a list", () => {
  // asked opens the menu of a row, picks an action, and returns what was sent for it.
  const asked = async (address: string, name: string, action: string, confirm?: string) => {
    const { page, problems, close } = await open(`/#/${address}`, {});
    const sent: string[] = [];
    page.on("request", (r) => r.method() === "POST" && sent.push(new URL(r.url()).pathname));
    await page.getByRole("button", { name: `Actions for ${name}` }).click();
    await page.getByRole("menuitem", { name: action }).click();
    if (confirm) {
      const dialog = page.getByRole("alertdialog");
      await dialog.waitFor();
      assert.deepEqual(await audit(page), []);
      assert.deepEqual(sent, [], "nothing is sent before it is confirmed");
      await dialog.getByRole("button", { name: confirm }).click();
    }
    for (let i = 0; i < 50 && sent.length === 0; i++) await page.waitForTimeout(50);
    assert.deepEqual(problems, []);
    await close();
    return sent;
  };

  test("a user is disabled and deleted, each once confirmed", async () => {
    const [disabled] = await asked(`${app}/users`, "周砚秋", "Disable", "Disable");
    assert.match(disabled, /\/users\/[^/]+:disable$/);
    const [deleted] = await asked(`${app}/users`, "周砚秋", "Delete", "Delete");
    assert.match(deleted, /\/users\/[^/]+:delete$/);
  });

  test("a machine is disabled at once, and an organization deleted once confirmed", async () => {
    const [disabled] = await asked(`${app}/machines`, "客服排班助手", "Disable");
    assert.match(disabled, /\/v1\/machines\/[^/]+:disable$/);
    const [deleted] = await asked(`${app}/organizations`, "Winter Catalogue Editorial Board", "Delete", "Delete");
    assert.match(deleted, /\/v1\/organizations\/org_2:delete$/);
  });
});

describe("a secret key", () => {
  test("only reads unless a full one is picked, and is shown once", async () => {
    const { page, problems, close } = await open(`/#/${app}/keys`);
    const sent: unknown[] = [];
    page.on("request", (r) => r.method() === "POST" && r.url().endsWith("/secretKeys") && sent.push(r.postDataJSON()));
    await page.getByRole("row", { name: /rk_…m4Zt/ }).getByText("Read-only").waitFor();
    await page.getByRole("row", { name: /sk_…x7Qa/ }).getByText("Full access").waitFor();
    await page.getByRole("list", { name: "Keys created and revoked" }).getByText("Created the read-only key …m4Zt").waitFor();
    for (const full of [false, true]) {
      await page.getByRole("button", { name: "Create key" }).click();
      const dialog = page.getByRole("dialog");
      await dialog.waitFor();
      if (full) await dialog.getByRole("button", { name: "Full access" }).click();
      await dialog.getByText(full ? "Does all that the app's backend may" : "It changes nothing and signs nobody in").waitFor();
      assert.deepEqual(await audit(page), []);
      await dialog.getByRole("button", { name: "Create", exact: true }).click();
      await page.getByText("Key created").waitFor();
      await page.locator("code", { hasText: "look_" }).waitFor();
      await page.getByRole("dialog").getByRole("button").last().click();
      await page.getByText("Key created").waitFor({ state: "hidden" });
    }
    assert.deepEqual(sent, [{ readOnly: true }, { readOnly: false }]);
    assert.deepEqual(problems, []);
    await close();
  });

  test("of the console's own app warns of what a full one can do", async () => {
    const { page, close } = await open(`/#/apps/${consoleApp}/keys`);
    await page.getByRole("button", { name: "Create key" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: "Full access" }).click();
    await dialog.getByText("can make anyone an operator of ward").waitFor();
    await close();
  });
});

describe("the icon of an app", () => {
  // drawn is a PNG image of one color, made in the page.
  const drawn = (page: Page, width: number, height: number) =>
    page.evaluate(([width, height]) => {
      const canvas = Object.assign(document.createElement("canvas"), { width, height });
      canvas.getContext("2d")!.fillRect(0, 0, width, height);
      return canvas.toDataURL("image/png").split(",")[1];
    }, [width, height]);
  const file = (base64: string, name = "icon.png", mimeType = "image/png") => ({ name, mimeType, buffer: Buffer.from(base64, "base64") });
  const settings = async (id: string) => {
    const opened = await open(`/#/apps/${id}/settings`);
    const box = opened.page.getByRole("group", { name: "App icon" });
    await box.waitFor();
    const sent: { path: string; image?: string }[] = [];
    opened.page.on("request", (r) => r.method() === "POST" && sent.push({ path: new URL(r.url()).pathname, image: (r.postDataJSON() as { image?: string }).image }));
    return { ...opened, box, sent, input: box.locator("input[type=file]") };
  };

  test("is looked at before it is saved, and may be dropped", async () => {
    const { page, box, sent, input, problems, close } = await settings("01a2a202-8d60-7a76-a67e-cdc8c056fd12");
    const image = await drawn(page, 300, 200);
    await input.setInputFiles(file(image));
    await box.locator("[data-icon=shown]").first().waitFor();
    assert.equal(await box.locator("[data-icon=shown]").count(), 3);
    assert.deepEqual(await audit(page), []);
    await box.getByRole("button", { name: "Discard" }).click();
    await box.getByRole("button", { name: "Choose an image" }).waitFor();
    assert.equal(await box.locator("[data-icon]").count(), 0);
    assert.deepEqual(sent, []);
    const dropped = await page.evaluateHandle((image) => {
      const data = new DataTransfer();
      data.items.add(new File([Uint8Array.from(atob(image), (c) => c.charCodeAt(0))], "icon.png", { type: "image/png" }));
      return data;
    }, image);
    await box.dispatchEvent("drop", { dataTransfer: dropped });
    await box.getByRole("button", { name: "Save" }).click();
    await page.getByText("Saved", { exact: true }).waitFor();
    assert.deepEqual(sent, [{ path: "/v1/apps/01a2a202-8d60-7a76-a67e-cdc8c056fd12:setIcon", image }]);
    assert.deepEqual(problems, []);
    await close();
  });

  test("says what is wrong with a file, and sends none of it", async () => {
    const { page, box, sent, input, close } = await settings(shop);
    const says = (text: string) => page.getByRole("alert").getByText(text).waitFor();
    await input.setInputFiles(file(await drawn(page, 100, 300)));
    await says("The image must be at least 128 pixels wide and high.");
    await input.setInputFiles(file(await drawn(page, 300, 2100)));
    await says("The image must be at most 2048 pixels wide and high.");
    await input.setInputFiles(file("AAAA", "icon.svg", "image/svg+xml"));
    await says("Choose a PNG, JPEG or WebP image.");
    await input.setInputFiles(file("AAAA"));
    await says("The image cannot be read.");
    assert.equal(await box.getByRole("button", { name: "Save" }).count(), 0);
    assert.deepEqual(sent, []);
    await close();
  });

  test("is removed once that is confirmed", async () => {
    const { page, box, sent, close } = await settings(shop);
    await box.locator("[data-icon=shown]").first().waitFor();
    await page.getByRole("list", { name: "Changes to the icon" }).getByText("Admin token").waitFor();
    await box.getByRole("button", { name: "Remove" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.waitFor();
    assert.deepEqual(sent, []);
    await dialog.getByRole("button", { name: "Remove" }).click();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(sent, [{ path: `/v1/apps/${shop}:removeIcon`, image: undefined }]);
    await close();
  });

  test("stands on the login page and in lists, or its letters when it cannot be had", async () => {
    const { page: at, close: shut } = await open(login({}, shop));
    await at.locator(".mark.shown").waitFor();
    assert.equal(await at.locator(".mark img").evaluate((i: HTMLImageElement) => i.naturalWidth > 0), true);
    await at.route("**/icon/**", (r) => r.abort());
    await at.reload();
    await at.locator(".mark:not(.shown)").waitFor();
    const tint = await at.locator(".mark").evaluate((m) => getComputedStyle(m).backgroundColor);
    await shut();
    const { page, close } = await open("/#/apps");
    const mark = (name: string) => page.locator("tr", { has: page.getByRole("link", { name, exact: true }) }).locator("[data-icon]").first();
    await page.locator("[role=row] [data-icon=shown], tr [data-icon=shown]").first().waitFor();
    assert.equal(await mark("山隅书店").getAttribute("data-icon"), "shown");
    assert.deepEqual([await mark("Fieldnotes").getAttribute("data-icon"), await mark("Fieldnotes").innerText()], ["missing", "F"]);
    // Letters stand on the same tint here as on the login page.
    await page.route("**/icon/**", (r) => r.abort());
    await page.reload();
    await mark("山隅书店").waitFor();
    assert.equal(await mark("山隅书店").evaluate((m) => getComputedStyle(m).backgroundColor), tint);
    await close();
  });
});

describe("the look of a sign-in", { concurrency: 3 }, () => {
  const menu = async (page: Page, id: string, value: string) => {
    await page.locator(`[popovertarget=${id}]`).click();
    await Promise.all([page.waitForURL("**/oauth2/look"), page.locator(`#${id} button[value="${value}"]`).click()]);
  };

  for (const javaScriptEnabled of [true, false]) {
    test(`a pick keeps the error, the name typed and the request, ${javaScriptEnabled ? "with" : "without"} a script`, async () => {
      const { page, close } = await open(login({ ui_theme: "" }), { javaScriptEnabled });
      await page.fill("[name=identifier]", "ada@example.com");
      await page.fill("[name=password]", "wrong");
      await press(page, "password");
      await page.locator("#error:not(:empty)").waitFor();
      await page.fill("[name=identifier]", "grace@example.com");
      await menu(page, "languages", "zh-CN");
      await menu(page, "themes", "dark");
      assert.equal(await page.locator("html").getAttribute("lang"), "zh-CN");
      assert.equal(await page.locator("html").getAttribute("class"), "dark");
      assert.equal(await page.locator("#error").innerText(), "账号或密码错误。");
      assert.equal(await page.locator("[name=identifier]").inputValue(), "grace@example.com");
      const action = new URL((await page.locator("#main").getAttribute("action"))!);
      const sent = Object.fromEntries(action.searchParams);
      assert.equal(action.origin + action.pathname, `${base}/oauth2/login`);
      assert.deepEqual(sent, Object.fromEntries(request({ ui_theme: "dark", ui_locales: "zh-CN" })));
      // The next step, and another page of the same browser, look the same.
      await page.locator("a", { hasText: "忘记密码" }).click();
      await page.locator("[name=email]").waitFor();
      assert.deepEqual([await page.locator("html").getAttribute("lang"), await page.locator("html").getAttribute("class")], ["zh-CN", "dark"]);
      await close();
    });
  }

  test("what is picked at ward goes on in the console, and what is picked there at ward", async () => {
    const { page, problems, close } = await open("/oauth2/login", {});
    // A console with nobody signed in goes to ward by itself.
    await page.goto(`${base}/#/apps`);
    await page.locator("[name=identifier]").waitFor();
    assert.equal(await page.locator("html").getAttribute("lang"), "en");
    await menu(page, "languages", "zh-CN");
    await menu(page, "themes", "dark");
    await page.fill("[name=identifier]", "linxia");
    await page.fill("[name=password]", "x");
    await press(page, "password");
    await page.getByRole("heading", { level: 1, name: "应用" }).waitFor();
    assert.deepEqual(await page.evaluate(() => [document.documentElement.lang, document.documentElement.className, location.search, location.hash]), ["zh-CN", "dark", "", "#/apps"]);
    // In the console: English and light, then out, which comes back to ward's page.
    await page.evaluate(() => { localStorage.setItem("ward.lang", "en"); localStorage.setItem("ward.scheme", "light"); sessionStorage.clear(); });
    await page.context().clearCookies({ name: /^ward_sso/ });
    await page.reload();
    await page.locator("[name=identifier]").waitFor();
    assert.deepEqual(await page.evaluate(() => [document.documentElement.lang, document.documentElement.className]), ["en", "light"]);
    assert.deepEqual(problems, []);
    await close();
  });

  test("under one look_domain a pick at ward is that of every console, and the other way round", async () => {
    const at = (name: string) => `https://${name}.look.test:${secure.port}`;
    const look = (page: Page) => page.evaluate(() => [document.documentElement.lang, document.documentElement.className]);
    const becomes = (page: Page, ...want: string[]) => page.waitForFunction((w) => `${document.documentElement.lang} ${document.documentElement.className}` === w, want.join(" "));
    // A console that kept a look of its own from before, and one that did not.
    const { page: a, problems, close } = await open("/oauth2/login", { colorScheme: "light", ignoreHTTPSErrors: true });
    await a.context().addInitScript(() => { if (location.hostname === "a.look.test" && !localStorage.getItem("ward.look-domain")) localStorage.setItem("ward.scheme", "dark"); });
    await a.goto(`${at("a")}/#/apps`);
    await a.locator("[name=identifier]").waitFor();
    assert.deepEqual(await look(a), ["en", "dark"]);
    await menu(a, "languages", "zh-CN");
    const b = await a.context().newPage();
    await b.goto(`${at("b")}/#/apps`);
    await b.locator("[name=identifier]").waitFor();
    assert.deepEqual(await look(b), ["zh-CN", "dark"]);
    await b.fill("[name=identifier]", "linxia");
    await b.fill("[name=password]", "x");
    await press(b, "password");
    await b.getByRole("heading", { level: 1, name: "应用" }).waitFor();
    assert.deepEqual(await look(b), ["zh-CN", "dark"]);
    // ward's page still says dark: what is picked there now is the later pick.
    await menu(a, "themes", "light");
    await b.evaluate(() => window.dispatchEvent(new Event("focus")));
    await becomes(b, "zh-CN", "light");
    // An answer that says again what the console asked with undoes nothing.
    await a.fill("[name=identifier]", "linxia");
    await a.fill("[name=password]", "x");
    await a.context().addCookies([{ name: "luminyra_language", value: "en", domain: ".look.test", path: "/" }]);
    await press(a, "password");
    await a.getByRole("heading", { level: 1, name: "Apps" }).waitFor();
    assert.deepEqual(await look(a), ["en", "light"]);
    // What is picked in the top bar holds on ward's page too, whose buttons are the bar's.
    const size = (page: Page, button: string) => page.locator(button).evaluate((e) => { const s = getComputedStyle(e); return [e.clientWidth, e.clientHeight, e.querySelector("svg")!.clientWidth, s.color]; });
    const pick = async (button: RegExp, item: string) => {
      await a.locator("header").getByRole("button", { name: button }).click();
      await a.getByRole("menuitemradio", { name: item }).click();
      await a.getByRole("menu").waitFor({ state: "hidden" });
    };
    await a.locator("header").getByRole("button", { name: "Switch to 中文" }).click();
    await becomes(a, "zh-CN", "light");
    await a.locator("header").getByRole("button", { name: "使用深色配色" }).click();
    await becomes(a, "zh-CN", "dark");
    assert.equal(await a.getByRole("menu").count(), 0);
    await pick(/^主题色/, "紫罗兰");
    await b.evaluate(() => window.dispatchEvent(new Event("focus")));
    await b.waitForFunction(() => document.documentElement.dataset.accent === "violet" && document.documentElement.lang === "zh-CN" && document.documentElement.classList.contains("dark"));
    const c = await a.context().newPage();
    await c.goto(`${at("c")}/#/apps`);
    await c.locator("[name=identifier]").waitFor();
    assert.deepEqual(await look(c), ["zh-CN", "dark"]);
    assert.equal(await c.locator("[popovertarget=languages]").getAttribute("title"), "语言: 中文");
    assert.deepEqual(await size(c, "[popovertarget=languages]"), await size(c, "[popovertarget=themes]"));
    assert.deepEqual((await size(c, "[popovertarget=languages]")).slice(0, 3), (await size(a, "header [aria-label^=切换到]")).slice(0, 3));
    for (const c of (await a.context().cookies()).filter((c) => c.name === "luminyra_theme")) assert.deepEqual([c.domain, c.secure, c.sameSite, c.httpOnly], [".look.test", true, "Lax", false]);
    assert.deepEqual(problems, []);
    await close();
  });

  test("the menus work from the keyboard, and Enter in a field still signs in", async () => {
    const { page, close } = await open(login());
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("name")), "identifier", "the first field has the focus");
    const reached: string[] = [];
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press("Tab");
      reached.push(await page.evaluate(() => document.activeElement?.getAttribute("name") ?? document.activeElement?.getAttribute("popovertarget") ?? document.activeElement?.tagName ?? ""));
      if (reached.at(-1) === "themes") break;
    }
    assert.deepEqual(reached, ["password", "action", "A", "languages", "themes"]);
    await page.keyboard.press("Enter");
    await page.locator("#themes").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Escape");
    await page.locator("#themes").waitFor({ state: "hidden" });
    await page.keyboard.press("Enter");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await Promise.all([page.waitForURL("**/oauth2/look"), page.keyboard.press("Enter")]);
    assert.equal(await page.locator("html").getAttribute("class"), "dark");
    await page.fill("[name=identifier]", "ada");
    await page.fill("[name=password]", "wrong");
    await page.locator("[name=password]").press("Enter");
    await page.locator("#error:not(:empty)").waitFor();
    assert.match(page.url(), /\/oauth2\/login/);
    await close();
  });
});

describe("by the keyboard", { concurrency: 3 }, () => {
  test("every control of the users' page is reached in turn, and shows that it has the focus", async () => {
    const { page, close } = await open(`/#/${app}/users`);
    await page.getByRole("link", { name: "周砚秋" }).waitFor();
    const reached = new Set<string>();
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press("Tab");
      const at = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement;
        if (!e || e === document.body) return null;
        const s = getComputedStyle(e);
        const seen = (s.outlineStyle !== "none" && s.outlineWidth !== "0px") || s.boxShadow.replace(/rgba\(0, 0, 0, 0\)[^,]*,?/g, "").trim() !== "" || !!e.closest("[class*=focus-within],[class*=has-]");
        return { name: (e.getAttribute("aria-label") ?? e.textContent ?? e.getAttribute("placeholder") ?? "").trim() || e.tagName, seen };
      });
      if (!at) break;
      assert.ok(at.seen, `${at.name} shows the focus`);
      reached.add(at.name);
    }
    for (const name of ["Overview", "Users", "My account", "Create user", "Search", "周砚秋"]) assert.ok([...reached].some((r) => r.includes(name)), `${name} is reached, of ${[...reached]}`);
    await close();
  });

  test("a dialog keeps the focus, says what is missing and gives the focus back", async () => {
    const { page, close } = await open(`/#/${app}/users`);
    const create = page.getByRole("button", { name: "Create user" });
    await create.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    for (let i = 0; i < 14; i++) {
      await page.keyboard.press("Tab");
      // The guard at the end hands the focus to the first field a frame later.
      const inside = await page.evaluate(async () => {
        for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame);
        return !!document.activeElement?.closest("[role=dialog]");
      });
      assert.ok(inside, "the focus stays in the dialog");
    }
    await dialog.getByLabel("Email", { exact: true }).press("Enter");
    await page.waitForFunction(() => document.activeElement?.getAttribute("aria-invalid") === "true");
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Escape");
    await dialog.waitFor({ state: "hidden" });
    await page.waitForFunction(() => document.activeElement?.textContent?.includes("Create user"));
    await close();
  });

  test("the graph of sign-ins is walked by the arrows, and an app's ways are changed from it", async () => {
    const { page, close } = await open("/#/");
    const app = page.getByRole("button", { name: /^拾光影像工作室.*; App;/ });
    await app.focus();
    await page.keyboard.press("ArrowRight");
    await page.locator("button:focus", { hasText: "; Way to sign in;" }).waitFor();
    await page.keyboard.press("ArrowLeft");
    await page.keyboard.press("Enter");
    const password = page.getByRole("dialog").getByRole("checkbox", { name: "Password" });
    await password.press("Space");
    await page.getByText("Users who sign in by Password alone").waitFor();
    // The graph dims what is not on the app's way meanwhile, below what axe asks for.
    assert.deepEqual(await audit(page, "[role=dialog]"), []);
    const [sent] = await Promise.all([page.waitForRequest((r) => r.url().endsWith(":setSignIn")), page.getByRole("button", { name: "Turn off Password" }).press("Enter")]);
    assert.deepEqual(sent.postDataJSON(), { methods: ["code"] });
    await page.getByRole("dialog").waitFor({ state: "hidden" });
    await close();
  });

  test("a way into the console itself goes only once that is confirmed, from the graph and from the settings", async () => {
    const { page, problems, close } = await open("/#/");
    const sent: unknown[] = [];
    page.on("request", (r) => r.url().endsWith(":setSignIn") && sent.push(r.postDataJSON()));
    const confirm = page.getByRole("alertdialog");
    await page.getByRole("button", { name: /^ward.*; App;/ }).click();
    await page.getByRole("dialog").getByRole("checkbox", { name: /^One-time code/ }).click();
    await page.getByRole("dialog").getByRole("checkbox", { name: "Password", exact: true }).click();
    await page.getByRole("button", { name: "Turn off Password" }).click();
    await confirm.getByText("the ways in that are left are: ").waitFor();
    assert.deepEqual(await audit(page, "[role=alertdialog]"), []);
    await confirm.getByRole("button", { name: "Cancel" }).click();
    await confirm.waitFor({ state: "hidden" });
    assert.deepEqual(sent, []);
    await page.getByRole("button", { name: "Turn off Password" }).click();
    await confirm.getByRole("button", { name: "Turn off Password" }).click();
    await confirm.waitFor({ state: "hidden" });
    await page.getByRole("dialog").waitFor({ state: "hidden" });
    assert.deepEqual(sent, [{ methods: ["code"] }]);
    await page.goto(`${base}/#/apps/${consoleApp}/sign-in`);
    await page.getByRole("checkbox", { name: /^One-time code/ }).click();
    await page.getByRole("checkbox", { name: "Password", exact: true }).click();
    await page.getByRole("button", { name: "Save" }).click();
    await confirm.getByText("ward bootstrap").waitFor();
    await page.keyboard.press("Escape");
    await confirm.waitFor({ state: "hidden" });
    assert.equal(sent.length, 1);
    assert.deepEqual(problems, []);
    await close();
  });

  test("a row's menu, a confirmation, a select and the search open and close", async () => {
    const { page, close } = await open(`/#/${app}/webhooks`);
    await page.getByRole("button", { name: "Table", exact: true }).click();
    const more = page.locator("table [aria-haspopup=menu]").first();
    await more.focus();
    await page.keyboard.press("Enter");
    await page.getByRole("menuitem").first().waitFor();
    // Keys go to the menu once it has the focus.
    await page.locator("[role=menuitem]:focus").waitFor();
    await page.keyboard.press("End");
    await page.locator("[role=menuitem]:focus", { hasText: "Delete" }).waitFor();
    await page.keyboard.press("Enter");
    await page.getByRole("alertdialog").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Escape");
    await page.getByRole("alertdialog").waitFor({ state: "hidden" });
    await page.goto(`${base}/#/${app}/sign-in`);
    const select = page.getByRole("combobox").first();
    await select.focus();
    await page.keyboard.press("Enter");
    await page.locator("[role=listbox] [role=option]:focus").waitFor();
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await page.getByRole("button", { name: "Save" }).first().waitFor();
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("dialog").getByRole("combobox").fill("Webhooks");
    await page.getByRole("option", { name: /Webhooks/ }).first().waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Enter");
    await page.waitForURL(/webhooks$/);
    await close();
  });
});
