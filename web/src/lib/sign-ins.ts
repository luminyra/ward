import type { Event } from "./api.ts";

const refused = new Set(["sign_in_failed", "sign_in_rejected", "password_rejected", "factor_rejected"]);

export const isRefusal = (type: string) => refused.has(type);
export const isSignIn = (type: string) => type === "signed_in" || refused.has(type);

export interface SignIns {
  ok: number;
  // failed are the refusals, by the type of their event, the most first.
  failed: { type: string; count: number }[];
  // from is the address most of several refusals came from, when one did.
  from?: { address: string; count: number };
}

// tally sums up the sign-ins among some events.
export function tally(events: Event[]): SignIns {
  const types = new Map<string, number>();
  const addresses = new Map<string, number>();
  let ok = 0;
  for (const e of events) {
    if (e.type === "signed_in") ok++;
    if (!isRefusal(e.type)) continue;
    types.set(e.type, (types.get(e.type) ?? 0) + 1);
    if (e.ipAddress) addresses.set(e.ipAddress, (addresses.get(e.ipAddress) ?? 0) + 1);
  }
  const most = <K>(m: Map<K, number>) => [...m].sort((a, b) => b[1] - a[1]);
  const total = [...types.values()].reduce((n, c) => n + c, 0);
  const [top] = most(addresses);
  return {
    ok,
    failed: most(types).map(([type, count]) => ({ type, count })),
    ...(top && top[1] > 1 && top[1] * 2 > total && { from: { address: top[0], count: top[1] } }),
  };
}
