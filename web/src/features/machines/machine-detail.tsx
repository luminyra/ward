import { zodResolver } from "@hookform/resolvers/zod";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { Copyable } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { relative, time } from "@luminyra/console/lib/format";
import { columns } from "@luminyra/console/lib/table";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { RowMenu } from "@luminyra/console/row-menu";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { List, ListItem, Section } from "@luminyra/console/section";
import { DatePicker } from "@luminyra/console/date-picker";
import { toDay } from "@luminyra/console/lib/days";
import { TagInput } from "@luminyra/console/tag-input";
import { Tags } from "@luminyra/console/tags";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Textarea } from "@luminyra/console/ui/textarea";
import { Clip, When } from "@luminyra/console/when";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Ban, KeyRound, Pencil, Power, QrCode, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Events } from "@/components/events";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@/components/detail-header";
import { machineIcon, Named } from "@/components/icons";
import { UserName } from "@/components/user-name";
import { Standing } from "@/features/machines";
import { api, enc, type Machine, type MachineKey } from "@/lib/api";
import { joinList, splitList } from "@/lib/lines";
import { keyState } from "@/lib/machine-state";
import { machineEventsQuery, machineQuery, organizationQuery, usePages } from "@/lib/queries";
import { required } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/machines/$machine");

// MachineDetail is one machine: what it may do, the keys it signs in with
// and what happened to it.
export function MachineDetail() {
  const { t } = useTranslation();
  const { app, machine: id } = page.useParams();
  const navigate = page.useNavigate();
  const q = useQuery(machineQuery(app, id));
  const organization = useQuery(organizationQuery(app, q.data?.organizationId ?? ""));
  const events = usePages(machineEventsQuery(app, id));
  const [editing, setEditing] = useState(false);
  const [adding, setAdding] = useState(false);
  const path = `/v1/machines/${enc(id)}`;
  const toggle = useMutation({ mutationFn: (verb: "enable" | "disable") => api.post(`${path}:${verb}`, {}, app) });
  const enroll = useMutation({ mutationFn: () => api.post<{ code: string; expireTime: string }>(`${path}:createEnrollmentCode`, {}, app), meta: { invalidates: false } });
  if (q.isError) return <DetailError name={id} error={q.error} />;
  if (!q.data) return <DetailHeaderSkeleton />;
  const m = q.data;
  const col = columns<MachineKey>();
  const cols = col.columns([
    col.accessor("name", { header: t("common.name"), cell: ({ row: { original: k } }) => <Named kind="credential"><span className="font-medium">{k.name || "—"}</span></Named> }),
    col.accessor("keyId", { header: "ID", meta: { className: "max-sm:hidden @max-3xl/table:hidden" }, cell: ({ getValue }) => <Clip max="max-w-40" className="font-mono text-xs text-muted-foreground">{getValue()}</Clip> }),
    col.accessor("algorithm", { header: t("machines.algorithm"), meta: { className: "max-sm:hidden @max-xl/table:hidden" } }),
    col.accessor((k) => k.lastUseTime ?? "", { id: "used", header: t("machines.lastUsed"), cell: ({ getValue }) => (getValue() ? <When value={getValue()} ago /> : <span className="text-muted-foreground">{t("machines.never")}</span>) }),
    col.accessor((k) => k.expireTime ?? "", { id: "expires", header: t("machines.expires"), cell: ({ getValue }) => <Expires value={getValue()} /> }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: k } }) => <RowMenu name={k.name || k.keyId} danger={{ label: t("common.remove"), icon: <Trash2 />, confirm: t("machines.removeKeyConfirm"), confirmLabel: t("common.remove"), onSelect: () => api.post(`${path}/keys/${enc(k.keyId)}:delete`, {}, app) }} />,
    }),
  ]);
  return (
    <>
      <DetailHeader
        name={m.displayName}
        icon={machineIcon(m.kind)}
        label={t("machines.about")}
        status={<><Standing machine={m} />{m.kind}</>}
        facts={[
          [t("machines.owner"), m.ownerUserId ? <UserName key="owner" app={app} id={m.ownerUserId} bare /> : t("machines.backend")],
          ["ID", <Copyable key="id" value={m.machineId} />],
          [t("common.created"), time(m.createTime)],
          [t("machines.organization"), m.organizationId && <Link key="organization" to="/apps/$app/organizations/$organization" params={{ app, organization: m.organizationId }} className="text-link">{organization.data?.name ?? m.organizationId}</Link>],
        ]}
        actions={
          <>
            <Button variant="outline" onClick={() => setEditing(true)}>
              <Pencil />
              {t("common.edit")}
            </Button>
            <RowMenu
              size="default"
              name={m.displayName}
              actions={[m.disabled ? { label: t("common.enable"), icon: <Power />, onSelect: () => toggle.mutate("enable") } : { label: t("common.disable"), icon: <Ban />, onSelect: () => toggle.mutate("disable") }]}
              danger={{ label: t("common.delete"), icon: <Trash2 />, confirm: t("machines.deleteConfirm", { name: m.displayName }), onSelect: async () => { await api.post(`${path}:delete`, {}, app); void navigate({ to: "/apps/$app/machines", params: { app } }); } }}
            />
          </>
        }
      />
      <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1fr)_20rem]">
        <div className="flex min-w-0 flex-col gap-5">
          <Section
            flush
            title={t("machines.keys")}
            description={t("machines.keysHint")}
            action={
              <>
                <Button size="sm" variant="outline" disabled={enroll.isPending} onClick={() => enroll.mutate()}>
                  <QrCode />
                  {t("machines.enroll")}
                </Button>
                <Button size="sm" onClick={() => setAdding(true)}>
                  <KeyRound />
                  {t("machines.addKey")}
                </Button>
              </>
            }
          >
            <DataTable columns={cols} rowId={(k) => k.keyId} data={m.keys} empty={t("machines.noKeys")} />
          </Section>
          <Events list={events} description={t("events.machineHint")} />
        </div>
        <Section flush title={t("machines.access")}>
          <List>
            <Granted title={t("machines.scopes")} hint={t("machines.scopesHint")} items={m.scopes} />
            <Granted title={t("users.roles")} items={m.roles} />
            {m.organizationId && <Granted title={t("organizations.roles")} items={m.organizationRoles} />}
          </List>
        </Section>
      </div>
      <Edit app={app} machine={m} open={editing} onOpenChange={setEditing} />
      <AddKey app={app} path={path} open={adding} onOpenChange={setAdding} />
      <SecretDialog value={enroll.data?.code ?? null} title={t("machines.code")} description={t("machines.codeHint", { when: relative(enroll.data?.expireTime) })} onClose={() => enroll.reset()} />
    </>
  );
}

// Expires is when a key ends, with a badge once that is near.
function Expires({ value }: { value: string }) {
  const { t } = useTranslation();
  if (!value) return <span className="text-muted-foreground">{t("machines.neverExpires")}</span>;
  const state = keyState({ expireTime: value });
  return (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
      <When value={value} ago />
      {state !== "ok" && (
        <Badge variant={state === "expired" ? "destructive" : "warning"}>
          {t(`machines.states.${state}`)}
        </Badge>
      )}
    </span>
  );
}

// Granted is one kind of what a machine may do.
function Granted({ title, hint, items }: { title: string; hint?: string; items: string[] }) {
  return (
    <ListItem className="flex-col items-start justify-center gap-1.5 py-3">
      <h3 className="font-medium">{title}</h3>
      <Tags items={items} />
      {hint && <p className="text-xs text-pretty text-muted-foreground">{hint}</p>}
    </ListItem>
  );
}

function Edit({ app, machine: m, open, onOpenChange }: { app: string; machine: Machine; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const values = { displayName: m.displayName, roles: joinList(m.roles), organizationRoles: joinList(m.organizationRoles), scopes: joinList(m.scopes) };
  const form = useForm({ resolver: zodResolver(z.object({ displayName: required.max(100), roles: z.string(), organizationRoles: z.string(), scopes: z.string() })), defaultValues: values });
  useResetOn(open, () => form.reset(values));
  return (
    <FormDialog form={form} open={open} onOpenChange={onOpenChange} title={t("common.editTitle", { name: m.displayName })} description={t("machines.editHint")} onSubmit={(v) => api.post(`/v1/machines/${enc(m.machineId)}:update`, { displayName: v.displayName, roles: splitList(v.roles), organizationRoles: splitList(v.organizationRoles), scopes: splitList(v.scopes) }, app)}>
      <FormField control={form.control} name="displayName" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField control={form.control} name="scopes" label={t("machines.scopes")} description={t("machines.scopesHint")}>
        {(field) => <TagInput {...field} mono />}
      </FormField>
      <FormField control={form.control} name="roles" label={t("users.roles")}>
        {(field) => <TagInput {...field} mono />}
      </FormField>
      {m.organizationId && (
        <FormField control={form.control} name="organizationRoles" label={t("organizations.roles")}>
          {(field) => <TagInput {...field} mono />}
        </FormField>
      )}
    </FormDialog>
  );
}

function AddKey({ app, path, open, onOpenChange }: { app: string; path: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(z.object({ publicKey: required, name: z.string().trim().max(100), expire: z.string() })), defaultValues: { publicKey: "", name: "", expire: "" } });
  return (
    <FormDialog
      form={form}
      open={open}
      onOpenChange={(next) => {
        form.reset();
        onOpenChange(next);
      }}
      title={t("machines.addKey")}
      description={t("machines.addKeyHint")}
      submitLabel={t("common.add")}
      onSubmit={(v) => api.post(`${path}/keys`, { publicKey: v.publicKey, name: v.name, ...(v.expire ? { expireTime: new Date(`${v.expire}T23:59:59`).toISOString() } : {}) }, app)}
    >
      <FormField control={form.control} name="publicKey" label={t("machines.publicKey")}>
        {(field) => <Textarea {...field} spellCheck={false} className="min-h-32 font-mono" placeholder={"-----BEGIN PUBLIC KEY-----\n…"} />}
      </FormField>
      <div className="grid gap-5 sm:grid-cols-2">
        <FormField control={form.control} name="name" label={t("common.name")} description={t("machines.keyNameHint")}>
          {(field) => <Input {...field} />}
        </FormField>
        <FormField control={form.control} name="expire" label={t("machines.expires")} description={t("machines.expireHint")}>
          {(field) => <DatePicker {...field} min={toDay(new Date())} clearable />}
        </FormField>
      </div>
    </FormDialog>
  );
}
