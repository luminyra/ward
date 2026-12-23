import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Plus, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { RowMenu } from "@/components/row-menu";
import { SecretDialog } from "@/components/secret-dialog";
import { TagInput } from "@/components/tag-input";
import { Tags } from "@/components/tags";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { When } from "@/components/when";
import { useResetOn } from "@/hooks/use-reset-on";
import { api, appPath, enc, type Webhook } from "@/lib/api";
import { joinList, splitList } from "@/lib/lines";
import { qk } from "@/lib/query-keys";
import { required, url } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/webhooks");

const eventTypes = ["user.*", "user.created", "user.updated", "user.deleted", "session.*", "session.ended", "session.push_tokens_changed"];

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
    col.accessor("eventTypes", { header: t("webhooks.events"), meta: { className: "max-sm:hidden" }, cell: ({ getValue }) => <Tags items={getValue()} none={t("webhooks.every")} /> }),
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
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(w) => w.webhookId} data={list.data} loading={list.isLoading} empty={t("webhooks.none")} />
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
        {(field) => <TagInput {...field} mono placeholder={t("webhooks.every")} suggestions={eventTypes.map((value) => ({ value }))} />}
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
