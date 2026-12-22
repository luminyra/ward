// eventTone says how an event reads: a refusal is bad, something taken
// away or changed a warning, and everything else plain.
export function eventTone(type: string): "ok" | "warn" | "bad" | "off" {
  if (/(_failed|_rejected|_reused)$|^disabled$/.test(type)) return "bad";
  if (/(_removed|_reset|_disabled|_revoked|_requested|_used)$/.test(type)) return "warn";
  if (/^(signed_in|enabled|enrolled|registered|created|email_verified)$|_(added|enabled|linked)$/.test(type)) return "ok";
  return "off";
}
