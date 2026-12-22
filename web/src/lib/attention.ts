import type { App } from "./api.ts";

// A Hint is something about an app's settings that its operator may want
// to look at; the overview lists them.
export type Hint = "no_client" | "insecure_url" | "phone_without_code";

function insecure(url: string): boolean {
  try {
    const u = new URL(url);
    return u.protocol === "http:" && !/^(localhost|127(\.\d+){3}|\[::1\])$/.test(u.hostname);
  } catch {
    return false;
  }
}

// hints lists what is worth a look in an app, the most pressing first.
export function hints(app: App): Hint[] {
  const out: Hint[] = [];
  if ([...app.redirectUris, ...app.allowedOrigins].some(insecure)) out.push("insecure_url");
  if (app.redirectUris.length === 0 && app.allowedOrigins.length === 0) out.push("no_client");
  if (app.signUp.includes("phone") && !app.signIn.includes("code")) out.push("phone_without_code");
  return out;
}
