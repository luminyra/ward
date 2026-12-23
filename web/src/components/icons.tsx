import { type EntityKind, EntityIcon } from "@luminyra/console/entity-icon";
import { Ban, Bot, CircleCheck, Cog, Cpu, Fingerprint, KeyRound, Link2, LockKeyhole, LogIn, LogOut, type LucideIcon, Mail, MessageSquareMore, Phone, RotateCcw, ShieldAlert, ShieldCheck, ShieldOff, ShieldX, Unlink, UserPen, UserPlus } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import type { App } from "@/lib/api";
import { waysOf, type Way } from "@/lib/sign-in-flow";
import { eventTone } from "@/lib/tone";

const ways: Record<Exclude<Way["kind"], "provider">, LucideIcon> = { password: LockKeyhole, code: MessageSquareMore, passkey: Fingerprint, other: KeyRound };

// ProviderMark is a provider's first letter, as a page of its accounts would
// have it: ward knows no picture of them.
const ProviderMark = ({ name }: { name: string }) => <span className="text-xs font-semibold">{[...name.trim()][0]?.toUpperCase() ?? "?"}</span>;

export function WayIcon({ way, color, className }: { way: Pick<Way, "kind" | "name">; color?: string; className?: string }) {
  if (way.kind === "provider") return <EntityIcon kind="provider" mark={<ProviderMark name={way.name} />} color={color} className={className} />;
  const Icon = ways[way.kind];
  return <EntityIcon kind="credential" mark={<Icon />} color={color} className={className} />;
}

export function useWayName() {
  const { t } = useTranslation();
  return (w: Pick<Way, "kind" | "name">) => (w.kind === "password" || w.kind === "code" ? t(`signIn.methods.${w.kind}`) : w.kind === "passkey" ? t("signIn.passkeys") : w.name);
}

// Ways are the ways into an app, each its icon and its name.
export function Ways({ app }: { app: App }) {
  const name = useWayName();
  return (
    <ul className="flex flex-wrap gap-x-3 gap-y-1 text-muted-foreground">
      {waysOf(app).map((w) => {
        const Icon = w.kind === "provider" ? null : ways[w.kind];
        return (
          <li key={w.id} className="inline-flex items-center gap-1.5 whitespace-nowrap">
            {Icon ? <Icon className="size-3.5 shrink-0" aria-hidden="true" /> : <Link2 className="size-3.5 shrink-0" aria-hidden="true" />}
            {name(w)}
          </li>
        );
      })}
    </ul>
  );
}

const machines: Record<string, LucideIcon> = { agent: Bot, bot: Bot, service: Cog, executor: Cpu };

export const machineIcon = (kind: string): LucideIcon => machines[kind] ?? Bot;

export function MachineIcon({ kind }: { kind: string }) {
  const Icon = machineIcon(kind);
  return <EntityIcon kind="model" mark={<Icon />} />;
}

const events: [RegExp, LucideIcon][] = [
  [/^signed_in$/, LogIn],
  [/^signed_out$|^sessions?_revoked$/, LogOut],
  [/^(registered|created)$/, UserPlus],
  [/^email_verified$/, CircleCheck],
  [/^email_/, Mail],
  [/^phone_/, Phone],
  [/^(password_rejected|sign_in_failed|sign_in_rejected|factor_rejected|token_rejected)$/, ShieldX],
  [/^token_reused$/, ShieldAlert],
  [/^password_reset$|_reset$|_regenerated$/, RotateCcw],
  [/^password_/, LockKeyhole],
  [/^disabled$/, Ban],
  [/^identity_linked$/, Link2],
  [/^identity_removed$/, Unlink],
  [/^passkey_/, Fingerprint],
  [/^totp_disabled$|_removed$/, ShieldOff],
  [/^(totp_enabled|enabled|recovery_code_used)$/, ShieldCheck],
  [/^(enrolled|key_)/, KeyRound],
];

const inks: Partial<Record<ReturnType<typeof eventTone>, string>> = { bad: "var(--destructive)", warn: "var(--warning)" };

// EventMark is what happened, in the color of how it reads.
export function EventMark({ type }: { type: string }) {
  const Icon = events.find(([re]) => re.test(type))?.[1] ?? UserPen;
  return <EntityIcon kind="event" mark={<Icon />} color={inks[eventTone(type)]} />;
}

// Named is the first cell of a table: the icon of what the row is, and its
// name, with a line under it. A narrow row keeps the room for the name.
export function Named({ kind, mark, color, children }: { kind: EntityKind; mark?: ReactNode; color?: string; children: ReactNode }) {
  return (
    <span className="flex min-w-0 items-center gap-3">
      <EntityIcon kind={kind} mark={mark} color={color} className="max-sm:hidden" />
      <span className="flex min-w-0 flex-col items-start">{children}</span>
    </span>
  );
}
