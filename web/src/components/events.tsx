import { useTranslation } from "react-i18next";

import { StatusPill, type Tone } from "@/components/cells";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { Section } from "@/components/section";
import { Clip, When } from "@/components/when";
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
