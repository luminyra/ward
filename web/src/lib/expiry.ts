import type { Machine, MachineKey } from "./api.ts";

// soon is how long before its end a key is pointed out.
export const soon = 30 * 86_400_000;

export interface ExpiringKey {
  machine: Machine;
  key: MachineKey;
  expired: boolean;
}

// expiring lists the keys of enabled machines that run out within 30 days, or
// have already, the soonest first.
export function expiring(machines: Machine[], now = Date.now()): ExpiringKey[] {
  return machines
    .filter((m) => !m.disabled)
    .flatMap((machine) => (machine.keys ?? []).map((key) => ({ machine, key, end: key.expireTime ? Date.parse(key.expireTime) : Infinity })))
    .filter(({ end }) => end < now + soon)
    .sort((a, b) => a.end - b.end)
    .map(({ machine, key, end }) => ({ machine, key, expired: end <= now }));
}
