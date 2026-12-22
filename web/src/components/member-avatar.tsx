import { cn } from "cn";

import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { initials } from "@/lib/avatar";

const sizes = { sm: "size-7 text-[0.65rem]", md: "size-10 text-sm", lg: "size-20 text-2xl" } as const;

// MemberAvatar is a person's initials on the brand's color.
export function MemberAvatar({ name, size = "md", className }: { name: string; size?: keyof typeof sizes; className?: string }) {
  return (
    <Avatar className={cn("rounded-full", sizes[size], className)}>
      <AvatarFallback className="bg-primary font-semibold text-primary-foreground">{initials(name)}</AvatarFallback>
    </Avatar>
  );
}
