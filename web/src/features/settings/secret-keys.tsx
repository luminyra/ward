import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Segmented } from "@luminyra/console/segmented";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Ban, Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { Named } from "@/components/icons";
import { UserName } from "@/components/user-name";
import { useSession } from "@/context/session";
import { api, type AppEvent, appPath, enc, type SecretKey } from "@/lib/api";
import { appEventsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

const page = getRouteApi("/apps/$app/keys");

// SecretKeys are the credentials of an app's backend.
export function SecretKeys() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const [secret, setSecret] = useState<string | null>(null);
  const list = useQuery({ queryKey: qk.secretKeys(app), queryFn: () => api.get<{ secretKeys: SecretKey[] }>(appPath(app, "/secretKeys")).then((r) => r.secretKeys ?? []) });
  const col = columns<SecretKey>();
  const cols = col.columns([
    col.accessor("hint", { header: t("keys.key"), cell: ({ row: { original: k } }) => <Named kind="credential"><code className="font-mono text-[13px]">{k.readOnly ? "rk_" : "sk_"}…{k.hint}</code></Named> }),
    col.accessor((k) => (k.readOnly ? "read" : "full"), { id: "may", header: t("keys.may"), cell: ({ getValue }) => <Badge variant={getValue() === "read" ? "secondary" : "warning"}>{t(getValue() === "read" ? "keys.readOnly" : "keys.full")}</Badge> }),
    col.accessor("createTime", { header: t("common.created"), cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.accessor((k) => k.revokeTime ?? "", { id: "state", header: t("common.state"), cell: ({ getValue }) => (getValue() ? <Badge variant="secondary">{t("keys.revoked")}</Badge> : <Badge variant="success">{t("users.active")}</Badge>) }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: k } }) =>
        k.revokeTime ? null : (
          <ConfirmDialog
            trigger={<Button size="sm" variant="quietDanger"><Ban data-icon="inline-start" />{t("keys.revoke")}</Button>}
            description={t("keys.revokeConfirm", { hint: k.hint })}
            confirmLabel={t("keys.revoke")}
            onConfirm={() => api.post(appPath(app, `/secretKeys/${enc(k.keyId)}:revoke`))}
          />
        ),
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.keys")} description={t("keys.description")} actions={<Create key={app} app={app} onCreated={setSecret} />} />
      <Card className="py-0">
        <DataTable error={list.error} columns={cols} rowId={(k) => k.keyId} data={list.data} loading={list.isLoading} empty={t("keys.none")} />
      </Card>
      <Changes app={app} />
      <SecretDialog value={secret} title={t("keys.created")} description={t("keys.createdHint")} onClose={() => setSecret(null)} />
    </>
  );
}

// Create asks what the key may do, which cannot be changed later. Nothing is
// picked for the console's own app, where a full key makes operators, but a key
// that only reads.
function Create({ app, onCreated }: { app: string; onCreated: (secret: string) => void }) {
  const { t } = useTranslation();
  const { config } = useSession();
  const own = app === config.client_id;
  const [open, setOpen] = useState(false);
  const form = useForm<{ may: "read" | "full" }>({ defaultValues: { may: "read" } });
  const may = form.watch("may");
  return (
    <FormDialog
      form={form}
      trigger={<Button><Plus />{t("keys.create")}</Button>}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset();
        setOpen(next);
      }}
      title={t("keys.create")}
      description={t("keys.fixed")}
      submitLabel={t("common.create")}
      destructive={own && may === "full"}
      done={null}
      onSubmit={(v) => api.post<{ secret: string }>(appPath(app, "/secretKeys"), { readOnly: v.may === "read" }).then((r) => onCreated(r.secret))}
    >
      <FormField control={form.control} name="may" label={t("keys.may")} description={t(may === "read" ? "keys.readOnlyHint" : own ? "keys.consoleHint" : "keys.fullHint")}>
        {(field) => <Segmented label={t("keys.may")} value={field.value} onChange={field.onChange} items={[{ value: "read", label: t("keys.readOnly") }, { value: "full", label: t("keys.full") }]} />}
      </FormField>
    </FormDialog>
  );
}

const told = { secret_key_created: "keys.toldCreated", read_only_key_created: "keys.toldReadOnly", secret_key_revoked: "keys.toldRevoked" } as const;

// Changes are the last keys made and revoked, and by whom.
function Changes({ app }: { app: string }) {
  const { t } = useTranslation();
  const { config } = useSession();
  const events = (useQuery(appEventsQuery(app)).data ?? []).filter((e): e is AppEvent & { type: keyof typeof told } => e.type in told).slice(0, 10);
  if (events.length === 0) return null;
  return (
    <ul aria-label={t("keys.changes")} className="mt-4 flex flex-col gap-1.5 text-xs text-muted-foreground">
      {events.map((e) => (
        <li key={`${e.time} ${e.type} ${e.keyHint}`} className="flex flex-wrap gap-x-2">
          <span>{t(told[e.type], { hint: e.keyHint })}</span>
          <span className="text-foreground">{e.userId ? <UserName app={config.client_id} id={e.userId} bare /> : t("settings.byToken")}</span>
          <When value={e.time} />
        </li>
      ))}
    </ul>
  );
}
