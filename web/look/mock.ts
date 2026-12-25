import { type ChildProcessWithoutNullStreams, spawn } from "node:child_process";
import { type IncomingMessage, request, type ServerResponse } from "node:http";
import path from "node:path";
import { createInterface } from "node:readline";

import type { Connect, Plugin } from "vite";

// mock answers as ward does, with made-up data, for looking at the console
// without a ward. Changes are accepted and forgotten. The login pages are
// ward's real ones, which login.go serves; without Go, signing in is a page
// with one button. The cookie "look" shows the console's other states: empty,
// error, slow or denied. bridge's preview answers with api and open alone, and
// signs in by itself, so it needs no Go.

const day = 86_400_000;
const at = (days: number, hours = 0) => new Date(Date.now() - days * day - hours * 3_600_000).toISOString();
const uid = (n: number) => `01a2a202-8db2-72e1-b280-${(0x2527dc3780 + n * 7919).toString(16).padStart(12, "0")}`;
const consoleApp = "77617264-0000-8000-8000-636f6e736f6c";

const app = (appId: string, name: string, days: number, rest: object) => ({
  appId, name, createTime: at(days), allowedOrigins: [], verifyEmailUrl: "", resetPasswordUrl: "", changeEmailUrl: "", poolId: appId, iconUrl: "", signUp: ["email"], signIn: ["password"],
  passkeyRpId: "", passkeyOrigins: [], redirectUris: ["https://app.example.com/callback"], postLogoutRedirectUris: [], identityProviders: [], ...rest,
});
const provider = (id: string, name: string) => ({ id, name, issuer: `https://${id}.example.com`, clientId: "ward", kind: "oidc" });
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const apps = [
  app(shop, "山隅书店", 212, { signUp: ["email", "username"], signIn: ["password", "code"], passkeyRpId: "shop.example.com", redirectUris: ["https://shop.example.com/callback"], postLogoutRedirectUris: ["https://shop.example.com/"], identityProviders: [provider("github", "GitHub"), provider("staff", "员工统一登录")] }),
  app("01a2a202-8d51-76f5-a2d8-edf9261bb394", "Fieldnotes", 198, { poolId: shop }),
  app("01a2a202-8d5b-7f81-9894-74224bdb64fe", "拾光影像工作室", 164, { signUp: ["email", "phone"], signIn: ["password", "code"], passkeyRpId: "studio.example.com" }),
  app("01a2a202-8d60-7a76-a67e-cdc8c056fd12", "Harbor Logistics Partner Portal", 97, { signUp: [], signIn: ["code"], redirectUris: ["http://portal.harbor.example/callback"] }),
  app("01a2a202-8d65-7045-88f4-0e773daed076", "内部实验台", 41, { redirectUris: [] }),
  app(consoleApp, "ward", 230, { signUp: [], redirectUris: ["http://localhost/"] }),
];

// The shop's icon is login.go's, or drawn here without it, which any digest
// leads to; that of the second app cannot be had.
const drawn = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0f766e"/><path d="M12 20l18 5v24l-18-5zM52 20l-18 5v24l18-5z" fill="#fff"/></svg>';
const icon = (origin: string, id: string) => `${origin}/oauth2/apps/${id}/icon/${"0".repeat(32)}/128.png`;
const iconic = (origin: string) => apps.map((a, i) => (i < 2 ? { ...a, iconUrl: icon(origin, a.appId) } : a));

const people: [string, string, string, string, number, boolean?, boolean?][] = [
  ["周砚秋", "yanqiu.zhou@example.com", "zhouyanqiu", "+8613800138001", 288],
  ["Marguerite Delacroix-Fontaine", "marguerite.delacroix-fontaine@research.example.org", "marguerite", "", 253],
  ["沈青禾", "qinghe@example.com", "qinghe", "+8613800138002", 221],
  ["Oluwaseun Adebayo", "seun.adebayo@example.com", "seun", "", 190, true, true],
  ["欧阳若云", "ouyang.ruoyun@example.com", "ruoyun", "+8613800138003", 162],
  ["陈默", "chenmo@example.com", "", "", 136],
  ["Ingrid Solberg", "ingrid@example.net", "ingrid", "", 113],
  ["", "", "night_reader_42", "", 91],
  ["顾南星", "nanxing.gu@example.com", "nanxing", "+8613800138004", 72, false, true],
  ["Tomás Herrera", "tomas@example.org", "tomas.h", "", 55, true],
  ["林见鹿", "jianlu.lin@example.com", "", "+8613800138005", 41],
  ["Priya Raghunathan", "priya.r@example.com", "priya", "", 33],
  ["许知远", "zhiyuan@example.com", "", "", 21],
  ["Amara Okafor", "amara@example.net", "amara", "", 12],
  ["何以宁", "yining.he@example.com", "yining", "+8613800138006", 6, false, true],
  ["Lukas Brandt", "lukas@example.org", "", "", 1],
];
const users = people.map(([displayName, email, username, phone, days, disabled = false, unverified = false], i) => ({
  userId: uid(i), displayName, email, emailVerified: !!email && !unverified, username, phone, phoneVerified: !!phone, disabled, createTime: at(days, 3.2),
}));
// The first two apps share the users above; the next two have a few of their own.
// The operator is in the console's app, and in bridge's, which is not listed.
const others: Record<string, typeof users> = {
  [apps[2].appId]: [
    { ...users[4], userId: uid(20), displayName: "许拾光", email: "guang@studio.example.com", username: "shiguang", phone: "+8613800138020" },
    { ...users[11], userId: uid(21), displayName: "Noor Haddad", email: "noor@studio.example.com", username: "noor", phone: "" },
  ],
  [apps[3].appId]: [{ ...users[6], userId: uid(30), displayName: "Henrik Dahl", email: "henrik@harbor.example", username: "", phone: "" }],
};
const usersOf = (appId: string) => {
  const of = apps.find((a) => a.appId === appId);
  if (!of || appId === consoleApp) return [me];
  return of.poolId === shop ? users : (others[appId] ?? []);
};
const me = { ...users[0], userId: uid(99), displayName: "林夏", email: "linxia@example.com", username: "linxia", phone: "" };

const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36";
const windows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36";
const event = (type: string, days: number, hours: number, ipAddress: string, userAgent: string) => ({ type, time: at(days, hours), ipAddress, userAgent });
const userEvents = [
  event("signed_in", 0, 2.3, "2001:db8:4f2::19", mac),
  event("signed_in", 1, 5.1, "203.0.113.24", "ShanyuBooks/2.4.1 (iPhone; iOS 20.1)"),
  event("sign_in_failed", 1, 21.4, "198.51.100.77", windows),
  event("sign_in_failed", 2, 11.2, "198.51.100.77", windows),
  event("signed_in", 3, 2.6, "203.0.113.24", mac),
  event("passkey_added", 9, 1.6, "203.0.113.24", mac),
  event("created", 288, 3.2, "", ""),
];
const myEvents = [
  event("signed_in", 0, 0.4, "203.0.113.8", mac),
  event("signed_in", 1, 1.5, "203.0.113.8", mac),
  event("password_rejected", 1, 1.6, "203.0.113.8", mac),
  event("signed_in", 4, 7, "198.51.100.12", "Mozilla/5.0 (iPhone; CPU iPhone OS 20_1 like Mac OS X) Version/20.1 Mobile/15E148 Safari/604.1"),
  event("totp_enabled", 16, 7, "203.0.113.8", mac),
];

const key = (name: string, made: number, expires?: number, used?: number) => ({ keyId: name, algorithm: "EdDSA", name, createTime: at(made), expireTime: expires === undefined ? undefined : at(-expires), lastUseTime: used === undefined ? undefined : at(used) });
const machine = (id: number, displayName: string, kind: string, keys: object[], disabled = false, ownerUserId = users[0].userId) => ({
  machineId: `machine_01a2a202-c074-7560-9414-be9${id}`, kind, displayName, ownerUserId, organizationId: "", roles: [], organizationRoles: [], scopes: ["orders.read"], disabled, keys, createTime: at(60 - id), updateTime: at(20),
});
const machines: Record<string, ReturnType<typeof machine>[]> = {
  [shop]: [machine(1, "客服排班助手", "agent", [key("night-shift-runner", 51, 9, 0.2)]), machine(2, "库存同步", "service", [key("stock-2026", 30, 150, 0.1)])],
  [apps[2].appId]: [machine(3, "底片归档", "service", [key("archive", 80, 100, 1)], false, uid(20))],
  [apps[3].appId]: [machine(4, "报关单解析", "agent", [], false, uid(30)), machine(5, "旧版对账", "service", [key("legacy", 90, 60)], true, uid(30))],
};
const allMachines = Object.values(machines).flat();
const session = (id: number, appId: string, days: number, ipAddress: string, userAgent: string, rest: object = {}) => ({
  sessionId: `s${id}`, appId, createTime: at(days, 3), lastUsedTime: at(days / 9, 0.4), expireTime: at(days - 90), current: false, singleSignOn: false, ipAddress, userAgent, ...rest,
});
const sessions = [
  session(1, consoleApp, 0, "203.0.113.8", mac, { current: true }),
  session(2, shop, 3, "203.0.113.24", "ShanyuBooks/2.4.1 (iPhone; iOS 20.1)", { device: { platform: "ios", name: "林夏的 iPhone" } }),
  session(3, consoleApp, 12, "2001:db8:4f2::19", windows, { singleSignOn: true }),
];
const webhook = (id: string, url: string, eventTypes: string[], description: string, days: number, enabled = true) => ({ webhookId: id, url, eventTypes, description, createTime: at(days), updateTime: at(days), enabled });
const webhooks = [
  webhook("w1", "https://api.shop.example.com/hooks/ward", ["user.created", "user.updated", "user.deleted"], "会员资料同步", 140),
  webhook("w2", "https://push.shop.example.com/sessions/ended-or-changed", ["session.*"], "", 62),
  webhook("w3", "https://staging.shop.example.com/hooks", [], "预发布环境", 8, false),
];
const template = (name: string, subject: string, text: string, custom = false) => ({ name, subject, text, custom });
const templates = [
  template("verify_email", "欢迎来到山隅书店，请验证邮箱", "你好，\n\n请在 {{.LinkHours}} 小时内打开下面的链接，验证 {{.Email}}：\n\n{{.Link}}\n\n山隅书店", true),
  template("reset_password", "Reset your {{.App}} password", "Open this link within {{.LinkHours}} hours to set a new password:\n\n{{.Link}}\n\nIf you did not ask for it, ignore this email."),
  template("change_email", "Confirm your new email address", "Open this link within {{.LinkHours}} hours to confirm {{.Email}}:\n\n{{.Link}}"),
  template("email_change_requested", "Your email address is about to change", "Someone asked to change the address of your {{.App}} account to {{.NewEmail}}."),
  template("email_changed", "Your email address changed", "The address of your {{.App}} account is now {{.NewEmail}}."),
  template("verification_code", "{{.Code}} is your {{.App}} code", "Your code is {{.Code}}. It works for {{.CodeMinutes}} minutes."),
];
const organizations = [
  { organizationId: "org_1", name: "山隅书店 · 城东分店", createTime: at(180) },
  { organizationId: "org_2", name: "Winter Catalogue Editorial Board", createTime: at(66) },
];

// made answers a change with what ward would have made.
function made(p: string): unknown {
  if (p.endsWith("/secretKeys") || p.endsWith("/webhooks") || p.endsWith(":rotateSecret")) return { secret: "look_" + "x7QaV2".repeat(6) };
  if (p.endsWith(":createEnrollmentCode")) return { code: "LOOK-7F3K-Q2ZD", expireTime: at(-1) };
  if (p === "/me:enrollTotp") return { secret: "JBSWY3DPEHPK3PXP", uri: "otpauth://totp/ward:linxia?secret=JBSWY3DPEHPK3PXP&issuer=ward" };
  if (p === "/me:confirmTotp" || p === "/me:createRecoveryCodes") return { codes: Array.from({ length: 8 }, (_, i) => `look-${(i * 7919 + 40961).toString(36)}-${(i * 104729 + 70001).toString(36)}`) };
  if (p === "/apps") return apps[0];
  if (p === "/organizations") return organizations[0];
  if (p === "/machines") return allMachines[0];
  if (p.endsWith("/users")) return users[0];
  return {};
}

function answer(method: string, url: URL, forApp: string): unknown {
  const p = decodeURIComponent(url.pathname).replace(/^\/v1/, "");
  if (method !== "GET") return made(p);
  if (p === "/me") return me;
  if (p === "/me/events") return { events: myEvents };
  if (p === "/me/sessions") return { sessions };
  if (p === "/me/factors") return { totp: true, recoveryCodesLeft: 8 };
  if (p === "/me/passkeys") return { passkeys: [] };
  if (p === "/me/identities") return { identities: [] };
  if (p === "/apps") return { apps: iconic(url.origin) };
  if (p === "/machines") {
    const owner = url.searchParams.get("ownerUserId");
    return { machines: (machines[forApp] ?? []).filter((m) => !owner || m.ownerUserId === owner) };
  }
  if (/^\/machines\/[^/]+$/.test(p)) return allMachines.find((m) => p.endsWith(m.machineId));
  if (/^\/machines\/[^/]+\/events$/.test(p)) return { events: userEvents.slice(0, 2).map((e) => ({ ...e, type: "enrolled", userAgent: "ward-sdk-go/0.25" })) };
  if (p === "/organizations") return { organizations: forApp === shop ? organizations : [] };
  if (/^\/organizations\/[^/]+\/members$/.test(p)) return { members: users.slice(0, 5).map((u, i) => ({ userId: u.userId, roles: [["owner", "buyer"], ["buyer"], [], ["editor"], ["buyer", "refund.approve"]][i], joinTime: at(170 - i * 23) })) };
  if (/^\/organizations\/[^/]+$/.test(p)) return organizations.find((o) => p.endsWith(o.organizationId));
  const [, whose] = /^\/users\/([^/]+)\/access$/.exec(p) ?? [];
  if (whose && !users.slice(0, 5).some((u) => u.userId === whose)) return { roles: whose === me.userId ? ["ward.admin"] : [], organizations: [] };
  if (whose) return { roles: ["refund.approve", "shop.admin"], organizations: [{ organization: organizations[0], roles: ["buyer", "owner"] }, { organization: organizations[1], roles: ["editor"] }] };
  const [, of = "", rest = ""] = /^\/apps\/([^/]+)(\/.*)?$/.exec(p) ?? [];
  if (rest === "/users") {
    // ward compares ignoring case.
    const q = url.searchParams.get("identifier")?.toLowerCase();
    return { users: usersOf(of).filter((u) => !q || [u.email, u.username, u.phone].some((x) => x.toLowerCase() === q)) };
  }
  if (/^\/users\/[^/]+$/.test(rest)) return usersOf(of).find((u) => rest === `/users/${u.userId}`);
  if (rest === "/events") return { events: of === shop ? [{ type: "icon_set", time: at(3), userId: me.userId }, { type: "icon_removed", time: at(4), userId: "" }, { type: "read_only_key_created", time: at(20), userId: me.userId, keyHint: "m4Zt" }, { type: "secret_key_revoked", time: at(60), userId: "", keyHint: "p9Lc" }] : [] };
  if (rest.endsWith("/events")) return { events: userEvents.slice(0, Number(url.searchParams.get("pageSize") ?? 50)) };
  if (rest.endsWith("/identities")) return { identities: [{ identityId: "1", provider: "GitHub", issuer: "", subject: "583231", email: "yanqiu.zhou@example.com", createTime: at(120) }] };
  if (rest === "/secretKeys") return { secretKeys: [{ keyId: "1", hint: "x7Qa", createTime: at(140) }, { keyId: "2", hint: "p9Lc", createTime: at(120), revokeTime: at(60) }, { keyId: "3", hint: "m4Zt", createTime: at(20), readOnly: true }] };
  if (rest === "/webhooks") return { webhooks: of === shop ? webhooks : [] };
  if (rest === "/mailTemplates") return { templates };
  return undefined;
}

// empty takes everything out of an answer's lists.
const empty = (v: unknown) => (v && typeof v === "object" ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, Array.isArray(x) ? [] : x])) : v);

// Login runs login.go and passes requests on to it.
class Login {
  #run?: ChildProcessWithoutNullStreams;
  #address?: Promise<string>;

  start() {
    const go = (command: string, args: string[]) =>
      new Promise<string>((resolve, reject) => {
        const run = spawn(command, [...args, "run", path.join(import.meta.dirname, "login.go")], { cwd: path.join(import.meta.dirname, "../.."), env: { ...process.env, GOWORK: "off" } });
        this.#run = run;
        run.on("error", reject);
        run.on("exit", () => reject(new Error("login.go ended")));
        run.stderr.pipe(process.stderr);
        createInterface(run.stdout).once("line", resolve);
      });
    this.#address = go("go", []).catch(() => go("mise", ["exec", "go", "--", "go"]));
    this.#address.catch((e: Error) => console.warn(`The login pages need Go: ${e.message}`));
  }

  // login.go ends with its input.
  stop() {
    this.#run?.stdin.end();
  }

  // pass returns false when there is no login.go to answer.
  async pass(req: IncomingMessage, res: ServerResponse, origin: string): Promise<boolean> {
    const address = await this.#address?.catch(() => "");
    if (!address) return false;
    const to = request(`http://${address}${req.url}`, { method: req.method, headers: { ...req.headers, "x-look-origin": origin } }, (from) => {
      res.writeHead(from.statusCode ?? 502, from.headers);
      from.pipe(res);
    });
    to.on("error", (e) => res.writeHead(502).end(e.message));
    req.pipe(to);
    return true;
  }
}

const b64 = (v: object) => Buffer.from(JSON.stringify(v)).toString("base64url");

const json = (res: ServerResponse, v: unknown, status = 200) => {
  res.statusCode = status;
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(v));
};
const originOf = (req: IncomingMessage) => `${req.headers["x-forwarded-proto"] === "https" ? "https" : "http"}://${req.headers.host}`;

// open is what ward tells anyone of its apps, their names and icons.
export const open: Connect.NextHandleFunction = (req, res, next) => {
  const url = new URL(req.url ?? "/", originOf(req));
  if (url.pathname === "/oauth2/apps") return json(res, { apps: iconic(url.origin).filter((a) => url.searchParams.getAll("app_id").includes(a.appId)).map((a) => ({ app_id: a.appId, name: a.name, icon_url: a.iconUrl })) });
  if (url.pathname.startsWith(`/oauth2/apps/${shop}/icon/`)) return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(drawn);
  if (url.pathname.startsWith("/oauth2/apps/")) return void res.writeHead(404).end();
  next();
};

// api is ward's admin API alone. A state other than the usual is in the
// address, as /look-error/v1/apps.
export const api: Connect.NextHandleFunction = (req, res, next) => {
  const url = new URL(req.url ?? "/", originOf(req));
  const [, state, rest] = /^(?:\/look-(\w+))?(\/v1\/.*)$/.exec(url.pathname) ?? [];
  if (!rest) return next();
  url.pathname = rest;
  // What the console starts with is answered, so that its pages open.
  const starts = rest === "/v1/me" || rest === "/v1/apps";
  if (state === "slow" && !starts) return;
  if (state === "denied") return json(res, { title: "Forbidden", status: 403, detail: "This account may not administer ward." }, 403);
  if (state === "error" && !starts) return json(res, { title: "Internal Server Error", status: 500, detail: "The database does not answer. Try again in a moment." }, 500);
  const found = answer(req.method ?? "GET", url, String(req.headers["x-ward-for-app"] ?? ""));
  if (found === undefined) return json(res, { title: "Not Found", status: 404, detail: "There is nothing of this ID." }, 404);
  json(res, state === "empty" ? empty(found) : found);
};

export function mock(): Plugin {
  const login = new Login();
  const handle: Connect.NextHandleFunction = async (req, res, next) => {
    const origin = originOf(req);
    const url = new URL(req.url ?? "/", origin);
    // The API's requests carry no cookies: the state goes in their address.
    const picked = /(?:^|; )look=(\w+)/.exec(req.headers.cookie ?? "")?.[1];
    if (url.pathname === "/config.json") return json(res, { issuer: origin, client_id: consoleApp, server: picked ? `/look-${picked}/` : "/", ...(/\.look\.test(:|$)/.test(req.headers.host ?? "") && { look_domain: "look.test" }) });
    if (url.pathname === "/oauth2/token") {
      let form = "";
      for await (const chunk of req) form += chunk;
      const nonce = Buffer.from(new URLSearchParams(form).get("code") ?? "", "base64url").toString().replace(/^look:/, "");
      const exp = Math.floor(Date.now() / 1000) + 86_400;
      return json(res, { access_token: "mock", token_type: "Bearer", expires_in: 86_400, id_token: `${b64({ alg: "none" })}.${b64({ iss: origin, aud: consoleApp, nonce, sub: me.userId, exp })}.` });
    }
    if (url.pathname === "/.well-known/openid-configuration" || url.pathname.startsWith("/oauth2/")) {
      if (await login.pass(req, res, origin)) return;
      if (url.pathname.startsWith("/oauth2/apps")) return open(req, res, next);
      const at = (p: string) => `${origin}/oauth2/${p}`;
      if (!url.pathname.startsWith("/oauth2/")) return json(res, { issuer: origin, authorization_endpoint: at("authorize"), token_endpoint: at("token"), end_session_endpoint: at("logout") });
      const to = new URL(url.searchParams.get(url.pathname.endsWith("logout") ? "post_logout_redirect_uri" : "redirect_uri") ?? "/", origin);
      to.searchParams.set("code", Buffer.from(`look:${url.searchParams.get("nonce")}`).toString("base64url"));
      to.searchParams.set("state", url.searchParams.get("state") ?? "");
      res.setHeader("Content-Type", "text/html; charset=utf-8");
      return void res.end(`<!doctype html><title>ward</title><p>ward's login pages need Go. <a href="${to.href.replaceAll("&", "&amp;").replaceAll('"', "&quot;")}">Go on</a>`);
    }
    api(req, res, next);
  };
  return {
    name: "ward-mock",
    configureServer(server) {
      login.start();
      server.httpServer?.once("close", () => login.stop());
      // The templates and the texts are compiled in.
      const port = path.join(import.meta.dirname, "../../internal/port");
      server.watcher.add(port).on("change", (file) => {
        if (!file.startsWith(port)) return;
        login.stop();
        login.start();
      });
      server.middlewares.use(handle);
    },
    configurePreviewServer(server) {
      login.start();
      server.httpServer.once("close", () => login.stop());
      server.middlewares.use(handle);
    },
  };
}
