import { cn } from "cn";

import type { App } from "@/lib/api";
import { initials } from "@/lib/avatar";

const sizes = { xs: "size-5 rounded-md text-[0.6rem]", sm: "size-7 rounded-lg text-xs", md: "size-10 rounded-xl text-sm" } as const;

// Tints that tell apps apart; each is told by its letters too.
const tints = [
  "bg-[light-dark(#e9f0ff,#1b2a4d)] text-[light-dark(#1f54de,#8fb4ff)]",
  "bg-[light-dark(#e1efec,#183a3a)] text-[light-dark(#0e6f68,#4dbfb0)]",
  "bg-[light-dark(#f3effe,#271f45)] text-[light-dark(#6d28d9,#c4b5fd)]",
  "bg-[light-dark(#fff2e8,#3a2416)] text-[light-dark(#b93f0b,#fdba74)]",
  "bg-[light-dark(#fdeef6,#3a1830)] text-[light-dark(#be185d,#f9a8d4)]",
];

// AppMark stands for an app: its letters on a tint of its own, by its ID.
export function AppMark({ app, size = "md", className }: { app: Pick<App, "appId" | "name">; size?: keyof typeof sizes; className?: string }) {
  const n = [...app.appId].reduce((sum, c) => sum + c.charCodeAt(0), 0);
  return (
    <span className={cn("grid shrink-0 place-items-center font-semibold", sizes[size], tints[n % tints.length], className)} aria-hidden="true">
      {initials(app.name)}
    </span>
  );
}
