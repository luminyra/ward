import { DetailError, DetailHeader as Header, DetailHeaderSkeleton } from "@luminyra/console/detail-header";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import type { ComponentProps } from "react";

export { DetailError, DetailHeaderSkeleton };

// DetailHeader heads the page of one person, machine or organization: an icon,
// or the person's letters. The middle column holds an email address or an ID.
export function DetailHeader(props: Omit<ComponentProps<typeof Header>, "mark" | "avatar" | "tint">) {
  return <Header {...props} avatar={props.icon ? undefined : <MemberAvatar name={props.name} size="lg" className="size-12 text-lg" />} factsClassName="lg:grid-cols-2 xl:grid-cols-[1fr_1.5fr_1fr]" />;
}
