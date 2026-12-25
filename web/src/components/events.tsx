import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { StateBar } from "@luminyra/console/charts/state-bar";
import { columns } from "@luminyra/console/lib/table";
import { ListItem, Section } from "@luminyra/console/section";
import { Clip, When } from "@luminyra/console/when";
import { cn } from "cn";
import { LogIn, ShieldX } from "lucide-react";
import { useTranslation } from "react-i18next";

import { EventMark } from "@/components/icons";
import { useEventName } from "@/hooks/use-event-name";
import type { Event } from "@/lib/api";
import type { usePages } from "@/lib/queries";
import { tally } from "@/lib/sign-ins";
import { eventTone } from "@/lib/tone";

// Events is the record of an account or a machine, newest first.
export function Events({ list, description }: { list: ReturnType<typeof usePages<Event>>; description: string }) {
  const { t } = useTranslation();
  const name = useEventName();
  const col = columns<Event>();
  const cols = col.columns([
    col.accessor("type", { header: t("events.what"), cell: ({ getValue }) => (
      <span className="flex items-center gap-3">
        <EventMark type={getValue()} />
        <span className={cn("whitespace-nowrap", eventTone(getValue()) === "bad" && "font-medium text-destructive")}>{name(getValue())}</span>
      </span>
    ) }),
    col.accessor("ipAddress", { header: t("events.address"), cell: ({ getValue }) => <span className="font-mono text-xs text-muted-foreground">{getValue() || "—"}</span> }),
    col.accessor("userAgent", { header: t("events.client"), meta: { className: "w-full max-w-0 max-sm:hidden @max-lg/table:hidden" }, cell: ({ getValue }) => (getValue() ? <Clip max="" className="text-xs text-muted-foreground">{getValue()}</Clip> : <span className="text-muted-foreground">—</span>) }),
    col.accessor("time", { header: t("common.time"), meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} /> }),
  ]);
  return (
    <Section flush title={t("events.title")} description={description}>
      <ErrorAlert error={list.error} className="mx-6 mb-6 w-auto" />
      <SignIns events={list.cursor.pages.flat()} more={list.cursor.hasMore} />
      {!list.error && <DataTable columns={cols} rowId={(e) => `${e.time} ${e.type}`} cursor={list.cursor} loading={list.loading} empty={t("events.none")} />}
    </Section>
  );
}

// EventItem is one of a few events, a row of a List.
export function EventItem({ event: e }: { event: Event }) {
  const name = useEventName();
  return (
    <ListItem className="min-h-15">
      <span className="flex min-w-0 items-center gap-3">
        <EventMark type={e.type} />
        <span className="flex min-w-0 flex-col leading-snug">
          <span className={eventTone(e.type) === "bad" ? "font-medium text-destructive" : undefined}>{name(e.type)}</span>
          <span className="truncate text-xs text-muted-foreground tabular-nums">{e.ipAddress}</span>
        </span>
      </span>
      <When value={e.time} ago />
    </ListItem>
  );
}

// SignIns sums up the sign-ins among the events read so far: how many were
// refused and why, and whether one address is behind them.
function SignIns({ events, more }: { events: Event[]; more: boolean }) {
  const { t } = useTranslation();
  const name = useEventName();
  const { ok, failed, from } = tally(events);
  if (!ok && !failed.length) return null;
  return (
    <div className="border-b px-4 pb-4 pt-4 -mb-4 sm:px-5">
      <StateBar label={t("events.signIns")} parts={[{ key: "ok", label: t("events.types.signed_in"), count: ok, tone: "ok", icon: LogIn }, ...failed.map((f) => ({ key: f.type, label: name(f.type), count: f.count, tone: "bad" as const, icon: ShieldX }))]}>
        <p className="text-sm font-medium">{t(more ? "events.recent" : "events.all", { count: events.length })}</p>
      </StateBar>
      {from && <p className="mt-2 text-sm text-pretty text-muted-foreground">{t("events.from", { address: from.address, count: from.count })}</p>}
    </div>
  );
}
