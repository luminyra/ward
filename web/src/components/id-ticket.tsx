import { IdTicket as Ticket, IdTicketSkeleton as Waiting } from "@luminyra/console/id-ticket";
import { initials } from "@luminyra/console/lib/avatar";
import { cn } from "cn";
import type { LucideIcon } from "lucide-react";
import type { ComponentProps } from "react";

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

// Its stub is wider than the other consoles', for the portrait.
const shape = "mb-10 xl:[--stub:15rem]";

// IdTicket heads the page of one person, machine or organization, with its
// portrait on the stub. The middle column holds an email address or an ID.
export function IdTicket({ icon, ...props }: Omit<ComponentProps<typeof Ticket>, "mark" | "stub" | "tint">) {
  return <Ticket {...props} stub={<Portrait name={props.name} icon={icon} className="w-full max-w-36" />} className={shape} nameClassName={props.name.length > 20 ? "text-2xl" : undefined} factsClassName="lg:grid-cols-2 xl:grid-cols-[1fr_1.7fr_1fr]" />;
}

export function IdTicketSkeleton() {
  return <Waiting className={shape} />;
}
