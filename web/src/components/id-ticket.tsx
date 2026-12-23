import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "cn";

import { Skeleton } from "@/components/ui/skeleton";
import { initials } from "@/lib/avatar";

// The figures on the tickets of ward's drawing are coral, sage and the blue
// of its lock.
const figures = ["text-[#e8705d]", "text-[#7c8a5c]", "text-[#46598c]"];

// Portrait is what the drawing shows on a ticket: a frame with clipped
// corners and in it a person's figure with their letters, or an icon.
function Portrait({ name, icon: Icon, className }: { name: string; icon?: LucideIcon; className?: string }) {
  const n = [...name].reduce((sum, c) => sum + c.charCodeAt(0), 0);
  return (
    <svg viewBox="0 0 160 176" className={cn(figures[n % figures.length], className)} aria-hidden="true">
      <path d="M18 6H142A12 12 0 0 0 154 18V158A12 12 0 0 0 142 170H18A12 12 0 0 0 6 158V18A12 12 0 0 0 18 6Z" fill="none" stroke="#7c8a5c" strokeWidth="2.5" />
      {Icon ? (
        <Icon x={40} y={48} width={80} height={80} strokeWidth={1.75} />
      ) : (
        <>
          <circle cx="80" cy="66" r="28" fill="currentColor" />
          <path d="M26 152C28 118 48 102 80 102S132 118 134 152Z" fill="currentColor" />
          <text x="80" y="141" textAnchor="middle" fontSize="26" fontWeight="600" fill="#fff8ea">
            {initials(name)}
          </text>
        </>
      )}
    </svg>
  );
}

const shape = "ticket mb-10 grid overflow-hidden rounded-3xl bg-ticket [--notch:12px] [--stub:11rem] max-sm:mask-none sm:grid-cols-[var(--stub)_minmax(0,1fr)] xl:[--stub:15rem]";

// IdTicket heads the page of one person, machine or organization: its
// portrait on the stub, and beside it its name, its state, what can be done
// with it and what is known of it. title names the browser's tab, if not name.
export function IdTicket({ name, title = name, icon, status, actions, label, facts }: { name: string; title?: string; icon?: LucideIcon; status?: ReactNode; actions?: ReactNode; label: string; facts: [label: string, value: ReactNode][] }) {
  return (
    <section className={shape}>
      <title>{`${title} · ward`}</title>
      <div className="drawing grid place-items-center border-dashed border-background p-6 max-sm:hidden sm:border-r-2">
        <Portrait name={name} icon={icon} className="w-full max-w-36" />
      </div>
      <div className="flex min-w-0 flex-col justify-between gap-7 p-6 sm:p-8">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0">
            <h1 className={cn("text-title break-words", name.length > 20 && "text-2xl")}>{name}</h1>
            {status && <div className="mt-2 flex items-center gap-2 text-sm text-muted-foreground">{status}</div>}
          </div>
          {actions && <div className="flex items-center gap-2">{actions}</div>}
        </div>
        <dl aria-label={label} className="grid gap-x-8 gap-y-3 text-sm sm:grid-cols-2 sm:gap-y-4 xl:grid-cols-[1fr_1.7fr_1fr]">
          {facts.map(([label, value]) => (
            <div key={label} className="flex min-w-0 gap-0.5 sm:flex-col">
              <dt className="shrink-0 text-muted-foreground max-sm:w-24">{label}</dt>
              <dd className="min-w-0 font-medium">{value || <span className="font-normal text-muted-foreground">—</span>}</dd>
            </div>
          ))}
        </dl>
      </div>
    </section>
  );
}

// IdTicketSkeleton is a ticket whose writing is on its way.
export function IdTicketSkeleton() {
  return (
    <div className={shape} role="status">
      <div className="drawing border-dashed border-background max-sm:hidden sm:border-r-2" />
      <div className="flex min-h-64 flex-col justify-between gap-7 p-6 sm:p-8">
        <Skeleton className="h-9 w-48 bg-ticket-line/60" />
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {Array.from({ length: 6 }, (_, i) => (
            <Skeleton key={i} className="h-5 w-3/4 bg-ticket-line/60" />
          ))}
        </div>
      </div>
    </div>
  );
}
