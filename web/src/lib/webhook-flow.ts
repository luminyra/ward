import type { Webhook } from "./api.ts";

// Every type of event an app's webhook can take, as package event lists them.
// app.deleted is not one: the app's webhooks are deleted with it.
export const eventTypes = ["user.created", "user.updated", "user.deleted", "session.ended", "session.push_tokens_changed", "machine.created", "machine.updated", "machine.deleted"] as const;
export type EventType = (typeof eventTypes)[number];

// eventPatterns are what a webhook may ask for, as the form suggests them.
export const eventPatterns = ["user.*", "session.*", "machine.*", ...eventTypes];

// takes reads a webhook's patterns as ward does: a type, a prefix ending in
// "*", or none for every type.
export function takes(w: Pick<Webhook, "eventTypes">, type: string): boolean {
  return w.eventTypes.length === 0 || w.eventTypes.some((p) => p === type || (p.endsWith("*") && type.startsWith(p.slice(0, -1))));
}
