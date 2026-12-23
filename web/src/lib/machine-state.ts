import type { Machine, MachineKey } from "./api.ts";
import { soon } from "./expiry.ts";

// The states a machine is in, by whether it can sign in and for how long.
export const machineStates = ["ok", "expiring", "expired", "noKey", "disabled"] as const;
export type MachineStanding = (typeof machineStates)[number];

export type KeyStanding = "ok" | "expiring" | "expired";

export function keyState(key: Pick<MachineKey, "expireTime">, now = Date.now()): KeyStanding {
  const end = key.expireTime ? Date.parse(key.expireTime) : Infinity;
  return end <= now ? "expired" : end < now + soon ? "expiring" : "ok";
}

// machineState goes by the key that lasts longest: with one good key left a
// machine still signs in.
export function machineState(m: Machine, now = Date.now()): MachineStanding {
  if (m.disabled) return "disabled";
  const keys = (m.keys ?? []).map((k) => keyState(k, now));
  if (!keys.length) return "noKey";
  return keys.includes("ok") ? "ok" : keys.includes("expiring") ? "expiring" : "expired";
}

// lastKey is the key a machine can sign in with for longest.
export function lastKey(m: Machine): MachineKey | undefined {
  return [...(m.keys ?? [])].sort((a, b) => (b.expireTime ? Date.parse(b.expireTime) : Infinity) - (a.expireTime ? Date.parse(a.expireTime) : Infinity) || 0)[0];
}
