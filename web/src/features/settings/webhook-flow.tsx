import { EntityIcon } from "@luminyra/console/entity-icon";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { FlowGraph, FlowKey, type FlowLink, type FlowNode } from "@luminyra/console/flow-graph";
import { color } from "@luminyra/console/lib/chart-colors";
import { Button } from "@luminyra/console/ui/button";
import { BellRing, Bot, CircleSlash, DoorOpen, type LucideIcon, Plus, UserMinus, UserPen, UserPlus } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import type { Webhook } from "@/lib/api";
import { type EventType, eventTypes, takes } from "@/lib/webhook-flow";

const icons: Record<EventType, LucideIcon> = {
  "user.created": UserPlus,
  "user.updated": UserPen,
  "user.deleted": UserMinus,
  "session.ended": DoorOpen,
  "session.push_tokens_changed": BellRing,
  "machine.created": Bot,
  "machine.updated": Bot,
  "machine.deleted": Bot,
};

// Events of one kind have one color, whoever takes them.
const slots: Record<string, number> = { user: 0, session: 1, machine: 2 };
const kinds = ["user", "session", "machine"] as const;
const kindOf = (type: string) => type.split(".")[0];

const host = (url: string) => {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
};
const path = (url: string) => {
  try {
    const u = new URL(url);
    return u.pathname + u.search;
  } catch {
    return "";
  }
};

// WebhookFlow draws which events go to which address, so that one nobody is
// told of stands out as much as one sent twice.
export function WebhookFlow({ webhooks, table, actions }: { webhooks: Webhook[]; table: (kept: Set<string>) => ReactNode; actions: (w: Webhook, close: () => void) => ReactNode }) {
  const { t } = useTranslation();
  const heard = (type: string) => webhooks.filter((w) => w.enabled && takes(w, type));
  const nodes: FlowNode[] = [
    ...eventTypes.map((type): FlowNode => {
      const Icon = icons[type];
      const count = heard(type).length;
      return { id: type, column: 0, label: t(`webhooks.types.${type.replace(".", "_") as "user_created"}`), sub: type, icon: <EntityIcon kind="event" mark={<Icon />} color={count ? color(slots[kindOf(type)]) : undefined} />, tone: count ? "ok" : "off", state: count ? undefined : t("webhooks.unheard") };
    }),
    ...webhooks.map((w): FlowNode => ({ id: w.webhookId, column: 1, label: host(w.url), sub: w.description || path(w.url), icon: <EntityIcon kind="endpoint" />, tone: w.enabled ? "ok" : "off", state: w.enabled ? undefined : t("webhooks.paused"), keywords: `${w.url} ${w.description}` })),
  ];
  const links: FlowLink[] = webhooks.flatMap((w) => eventTypes.filter((type) => takes(w, type)).map((type): FlowLink => ({ from: type, to: w.webhookId, value: 1, color: w.enabled ? color(slots[kindOf(type)]) : undefined, tone: w.enabled ? "ok" : "off", dashed: !w.enabled })));
  return (
    <FlowGraph
      label={t("webhooks.summary", { count: webhooks.length })}
      columns={[{ title: t("webhooks.events") }, { title: t("webhooks.address"), share: 1.5 }]}
      nodes={nodes}
      links={links}
      search={t("webhooks.search")}
      filters={[{ id: "paused", label: t("webhooks.paused"), icon: <CircleSlash />, test: (n) => n.column === 1 && n.tone === "off" }]}
      table={table}
      detail={(n, close) => {
        const w = webhooks.find((x) => x.webhookId === n.id);
        if (w)
          return (
            <>
              <code className="font-mono text-xs break-all text-muted-foreground">{w.url}</code>
              {w.description && <p className="text-sm">{w.description}</p>}
              {actions(w, close)}
            </>
          );
        const to = heard(n.id);
        return (
          <>
            <p className="text-sm text-pretty text-muted-foreground">{to.length ? t("webhooks.goesTo") : t("webhooks.unheardHint")}</p>
            <ul className="flex flex-col gap-1 text-sm">
              {to.map((x) => (
                <li key={x.webhookId} className="font-mono text-xs break-all">
                  {x.url}
                </li>
              ))}
            </ul>
          </>
        );
      }}
      legend={
        <>
          {kinds.map((k) => (
            <FlowKey key={k} color={color(slots[k])}>
              {t(`webhooks.kinds.${k}`)}
            </FlowKey>
          ))}
          <span>{t("webhooks.legend")}</span>
        </>
      }
    />
  );
}

export function NoWebhooks({ onAdd }: { onAdd: () => void }) {
  const { t } = useTranslation();
  return (
    <FlowEmpty
      columns={[{ title: t("webhooks.events"), kind: "event" }, { title: t("webhooks.address"), kind: "endpoint" }]}
      action={
        <Button onClick={onAdd}>
          <Plus />
          {t("webhooks.create")}
        </Button>
      }
    >
      {t("webhooks.empty")}
    </FlowEmpty>
  );
}
