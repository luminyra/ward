import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { PageHeader } from "@luminyra/console/page-header";
import { RowMenu } from "@luminyra/console/row-menu";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { TagInput } from "@luminyra/console/tag-input";
import { Tags } from "@luminyra/console/tags";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Field, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Switch } from "@luminyra/console/ui/switch";
import { When } from "@luminyra/console/when";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api, appPath, enc, type Webhook } from "@/lib/api";
import { joinList, splitList } from "@/lib/lines";
import { qk } from "@/lib/query-keys";
import { required, url } from "@/lib/schemas";
import { eventPatterns } from "@/lib/webhook-flow";

import { NoWebhooks, WebhookFlow } from "./webhook-flow";

const page = getRouteApi("/apps/$app/webhooks");

// Webhooks are where ward tells an app what happened to its users.
export function Webhooks() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const list = useQuery({ queryKey: qk.webhooks(app), queryFn: () => api.get<{ webhooks: Webhook[] }>(appPath(app, "/webhooks")).then((r) => r.webhooks ?? []) });
  const [editing, setEditing] = useState<Webhook | "new" | null>(null);
  const [rotating, setRotating] = useState<Webhook | null>(null);
  const [secret, setSecret] = useState<string | null>(null);
  const path = (w: Webhook, verb = "") => appPath(app, `/webhooks/${enc(w.webhookId)}${verb}`);
  const toggle = useMutation({ mutationFn: ({ w, enabled }: { w: Webhook; enabled: boolean }) => api.patch(path(w), { enabled }) });
  const col = columns<Webhook>();
  const cols = col.columns([
    col.accessor("url", {
      header: "URL",
      meta: { className: "w-1/2 max-w-0" },
      cell: ({ row: { original: w } }) => (
        <span className="flex min-w-0 flex-col">
          <span className="font-medium break-all">{w.url}</span>
          {w.description && <span className="text-xs text-muted-foreground">{w.description}</span>}
        </span>
      ),
    }),
    col.accessor("eventTypes", { header: t("webhooks.events"), cell: ({ getValue }) => <Tags items={getValue()} none={t("webhooks.every")} /> }),
    col.accessor("enabled", { header: t("webhooks.enabled"), cell: ({ row: { original: w } }) => <Switch aria-label={t("webhooks.enable", { url: w.url })} checked={w.enabled} disabled={toggle.isPending} onCheckedChange={(enabled) => toggle.mutate({ w, enabled })} /> }),
    col.accessor("createTime", { header: t("common.created"), meta: { className: "whitespace-nowrap @max-[52rem]/table:hidden" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: w } }) => <RowMenu name={w.url} onEdit={() => setEditing(w)} actions={[{ label: t("webhooks.rotate"), icon: <RefreshCw />, onSelect: () => setRotating(w) }]} danger={{ label: t("common.delete"), icon: <Trash2 />, confirm: t("webhooks.deleteConfirm", { url: w.url }), onSelect: () => api.del(path(w)) }} />,
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.webhooks")} description={t("webhooks.description")} actions={<Button onClick={() => setEditing("new")}><Plus />{t("webhooks.create")}</Button>} />
      <Card className="py-0">
        {list.data?.length === 0 ? (
          <NoWebhooks onAdd={() => setEditing("new")} />
        ) : list.data ? (
          <WebhookFlow
            webhooks={list.data}
            table={(kept) => <DataTable columns={cols} rowId={(w) => w.webhookId} data={list.data.filter((w) => kept.has(w.webhookId))} />}
            actions={(w, close) => (
              <>
                <label className="flex items-center gap-2.5 text-sm">
                  <Switch checked={w.enabled} disabled={toggle.isPending} onCheckedChange={(enabled) => toggle.mutate({ w, enabled })} />
                  {t("webhooks.enabledHint")}
                </label>
                <div className="flex flex-wrap gap-2 border-t pt-3">
                  <Button size="sm" variant="outline" onClick={() => { close(); setEditing(w); }}>
                    <Pencil />
                    {t("common.edit")}
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => { close(); setRotating(w); }}>
                    <RefreshCw />
                    {t("webhooks.rotate")}
                  </Button>
                </div>
              </>
            )}
          />
        ) : (
          <DataTable error={list.error} columns={cols} rowId={(w) => w.webhookId} loading={list.isLoading} />
        )}
      </Card>
      <Edit app={app} webhook={editing} onClose={() => setEditing(null)} onSecret={setSecret} />
      <ConfirmDialog open={rotating !== null} onOpenChange={(open) => !open && setRotating(null)} description={t("webhooks.rotateConfirm")} confirmLabel={t("webhooks.rotate")} onConfirm={async () => setSecret((await api.post<{ secret: string }>(path(rotating!, ":rotateSecret"))).secret)} />
      <SecretDialog value={secret} title={t("webhooks.secret")} description={t("webhooks.secretHint")} onClose={() => setSecret(null)} />
    </>
  );
}

function Edit({ app, webhook, onClose, onSecret }: { app: string; webhook: Webhook | "new" | null; onClose: () => void; onSecret: (secret: string) => void }) {
  const { t } = useTranslation();
  const adding = webhook === "new";
  const form = useForm({ resolver: zodResolver(z.object({ url: url.pipe(required), events: z.string(), description: z.string().trim(), enabled: z.boolean() })), defaultValues: { url: "", events: "", description: "", enabled: true } });
  useResetOn(webhook, (w) => w && form.reset(w === "new" ? { url: "", events: "", description: "", enabled: true } : { url: w.url, events: joinList(w.eventTypes), description: w.description, enabled: w.enabled }));
  return (
    <FormDialog
      form={form}
      open={webhook !== null}
      onOpenChange={(open) => !open && onClose()}
      title={t(adding ? "webhooks.create" : "webhooks.edit")}
      submitLabel={adding ? t("common.create") : undefined}
      done={adding ? null : undefined}
      onSubmit={async (v) => {
        const body = { url: v.url, description: v.description, enabled: v.enabled };
        if (webhook === "new") onSecret((await api.post<{ secret: string }>(appPath(app, "/webhooks"), { ...body, eventTypes: splitList(v.events) })).secret);
        else await api.patch(appPath(app, `/webhooks/${enc(webhook!.webhookId)}`), { ...body, eventTypes: { patterns: splitList(v.events) } });
      }}
    >
      <FormField control={form.control} name="url" label="URL" description={t("webhooks.urlHint")}>
        {(field) => <Input {...field} type="url" placeholder="https://api.example.com/hooks/ward" />}
      </FormField>
      <FormField control={form.control} name="events" label={t("webhooks.events")} description={t("webhooks.eventsHint")}>
        {(field) => <TagInput {...field} mono placeholder={t("webhooks.every")} suggestions={eventPatterns.map((value) => ({ value }))} />}
      </FormField>
      <FormField control={form.control} name="description" label={t("webhooks.note")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField control={form.control} name="enabled">
        {({ value, onChange, id }) => (
          <Field orientation="horizontal">
            <Switch id={id} checked={value} onCheckedChange={onChange} />
            <FieldLabel htmlFor={id}>{t("webhooks.enabledHint")}</FieldLabel>
          </Field>
        )}
      </FormField>
    </FormDialog>
  );
}
