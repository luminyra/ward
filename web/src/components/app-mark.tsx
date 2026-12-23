import { initials } from "@luminyra/console/lib/avatar";
import { cn } from "cn";

import type { App } from "@/lib/api";
import { useAppTint } from "@/lib/queries";

const sizes = { xs: "size-5 rounded-md text-[0.6rem]", sm: "size-7 rounded-lg text-xs", md: "size-10 rounded-xl text-sm" } as const;

// AppMark stands for an app: its letters on its own tint.
export function AppMark({ app, size = "md", className }: { app: Pick<App, "appId" | "name">; size?: keyof typeof sizes; className?: string }) {
  const tint = useAppTint(app.appId);
  return (
    <span className={cn("grid shrink-0 place-items-center font-semibold", sizes[size], tint, className)} aria-hidden="true">
      {initials(app.name)}
    </span>
  );
}
