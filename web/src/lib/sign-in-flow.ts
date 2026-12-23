import type { App, IdentityProvider } from "./api.ts";

// A Way is one way into an app: ward's own (password, code, passkey) or a
// provider's account.
export interface Way {
  id: string;
  kind: "password" | "code" | "passkey" | "provider" | "other";
  // name is a provider's, or that of a way the console has no words for.
  name: string;
  provider?: IdentityProvider;
}

export function waysOf(app: App): Way[] {
  return [
    ...app.signIn.map((m): Way => ({ id: m, kind: m === "password" || m === "code" ? m : "other", name: m })),
    ...(app.passkeyRpId ? [{ id: "passkey", kind: "passkey", name: "" } as Way] : []),
    ...app.identityProviders.map((p): Way => ({ id: `provider:${p.id} ${p.issuer}`, kind: "provider", name: p.name, provider: p })),
  ];
}

// A Pool is some users and the apps that sign them in. ward gives a pool no
// name of its own: it goes by the first app that had it.
export interface Pool {
  id: string;
  name: string;
  // slot is its color's place: pools take the colors in the order they were
  // made, and those past the sixth share the gray one.
  slot: number;
  apps: App[];
  ways: { way: Way; apps: App[] }[];
}

export function poolsOf(apps: App[]): Pool[] {
  const pools = new Map<string, Pool>();
  for (const app of [...apps].sort((a, b) => a.createTime.localeCompare(b.createTime) || a.appId.localeCompare(b.appId))) {
    const pool = pools.get(app.poolId) ?? { id: app.poolId, name: app.name, slot: pools.size < 6 ? pools.size : -1, apps: [], ways: [] };
    pools.set(app.poolId, pool);
    pool.apps.push(app);
    for (const way of waysOf(app)) {
      const known = pool.ways.find((w) => w.way.id === way.id);
      if (known) known.apps.push(app);
      else pool.ways.push({ way, apps: [app] });
    }
  }
  return [...pools.values()];
}
