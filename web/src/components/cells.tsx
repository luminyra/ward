import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "cn";

// Table cells richer than text, the same on every list: a status pill
// and a titled cell. Text stays in the text inks; color
// marks state and nothing else.

export type Tone = "ok" | "warn" | "bad" | "off" | "info";

const tones: Record<Tone, string> = { ok: "pill-ok", warn: "pill-warn", bad: "pill-bad", off: "pill-off", info: "pill-info" };

// StatusPill is a state with a dot and a word, never color alone.
export function StatusPill({ tone, children }: { tone: Tone; children: ReactNode }) {
  return <span className={cn("pill", tones[tone])}>{children}</span>;
}

// TitleCell is a row's name: an icon or mark in a tile, the name and a
// quieter line under it.
export function TitleCell({ mark, icon: Icon, title, sub }: { mark?: ReactNode; icon?: LucideIcon; title: ReactNode; sub?: ReactNode }) {
  return (
    <span className="flex min-w-0 items-center gap-3">
      {mark ?? (Icon && (
        <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground" aria-hidden="true">
          <Icon className="size-4" />
        </span>
      ))}
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="truncate font-medium">{title}</span>
        {sub && <span className="truncate text-xs text-muted-foreground">{sub}</span>}
      </span>
    </span>
  );
}
