import { StatusPill, type Tone } from "@luminyra/console/cells";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { Section } from "@luminyra/console/section";
import { Clip, When } from "@luminyra/console/when";
import { useTranslation } from "react-i18next";

import { useEventName } from "@/hooks/use-event-name";
import type { Event } from "@/lib/api";
import type { usePages } from "@/lib/queries";
import { eventTone } from "@/lib/tone";

// Events is the record of an account or a machine, newest first.
export function Events({ list, description }: { list: ReturnType<typeof usePages<Event>>; description: string }) {
  const { t } = useTranslation();
  const name = useEventName();
  const col = columns<Event>();
  const cols = col.columns([
    col.accessor("type", { header: t("events.what"), cell: ({ getValue }) => <StatusPill tone={eventTone(getValue()) as Tone}>{name(getValue())}</StatusPill> }),
    col.accessor("ipAddress", { header: t("events.address"), cell: ({ getValue }) => <span className="font-mono text-xs text-muted-foreground">{getValue() || "—"}</span> }),
    col.accessor("userAgent", { header: t("events.client"), meta: { className: "w-full max-w-0 max-sm:hidden @max-lg/table:hidden" }, cell: ({ getValue }) => (getValue() ? <Clip max="" className="text-xs text-muted-foreground">{getValue()}</Clip> : <span className="text-muted-foreground">—</span>) }),
    col.accessor("time", { header: t("common.time"), meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} /> }),
  ]);
  return (
    <Section flush title={t("events.title")} description={description}>
      <ErrorAlert error={list.error} className="mx-6 mb-6 w-auto" />
      {!list.error && <DataTable columns={cols} rowId={(e) => `${e.time} ${e.type}`} cursor={list.cursor} loading={list.loading} empty={t("events.none")} />}
    </Section>
  );
}
