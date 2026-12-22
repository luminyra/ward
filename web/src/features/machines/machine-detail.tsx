import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Ban, KeyRound, Pencil, Power, QrCode, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { Events } from "@/components/events";
import { Copyable, Facts } from "@/components/facts";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { RowMenu } from "@/components/row-menu";
import { SecretDialog } from "@/components/secret-dialog";
import { Section } from "@/components/section";
import { TagInput } from "@/components/tag-input";
import { Tags } from "@/components/tags";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { UserName } from "@/components/user-name";
import { Clip, When } from "@/components/when";
import { MachineState } from "@/features/machines";
import { useResetOn } from "@/hooks/use-reset-on";
import { api, enc, type Machine, type MachineKey } from "@/lib/api";
import { relative, time } from "@/lib/format";
import { joinList, splitList } from "@/lib/lines";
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
  if (q.isError) return <ErrorAlert error={q.error} />;
  if (!q.data) return <Skeleton className="h-64" />;
  const m = q.data;
  const col = columns<MachineKey>();
  const cols = col.columns([
    col.accessor("name", { header: t("common.name"), cell: ({ row: { original: k } }) => <span className="font-medium">{k.name || "—"}</span> }),
    col.accessor("keyId", { header: "ID", meta: { className: "max-md:hidden" }, cell: ({ getValue }) => <Clip max="max-w-40" className="font-mono text-xs text-muted-foreground">{getValue()}</Clip> }),
    col.accessor("algorithm", { header: t("machines.algorithm") }),
    col.accessor((k) => k.lastUseTime ?? "", { id: "used", header: t("machines.lastUsed"), cell: ({ getValue }) => (getValue() ? <When value={getValue()} ago /> : <span className="text-muted-foreground">{t("machines.never")}</span>) }),
    col.accessor((k) => k.expireTime ?? "", { id: "expires", header: t("machines.expires"), cell: ({ getValue }) => (getValue() ? <When value={getValue()} ago /> : <span className="text-muted-foreground">{t("machines.neverExpires")}</span>) }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: k } }) => <RowMenu name={k.name || k.keyId} danger={{ label: t("common.remove"), icon: <Trash2 />, confirm: t("machines.removeKeyConfirm"), confirmLabel: t("common.remove"), onSelect: () => api.post(`${path}/keys/${enc(k.keyId)}:delete`, {}, app) }} />,
    }),
  ]);
  return (
    <>
      <PageHeader
        title={m.displayName}
        description={<span className="inline-flex items-center gap-2"><MachineState disabled={m.disabled} />{m.kind}</span>}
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
      <div className="grid gap-6 lg:grid-cols-12">
        <Section className="self-start lg:col-span-5" title={t("machines.about")}>
          <Facts
            items={[
              [t("machines.owner"), m.ownerUserId ? <UserName key="owner" app={app} id={m.ownerUserId} /> : t("machines.backend")],
              [t("machines.organization"), m.organizationId && <Link key="organization" to="/apps/$app/organizations/$organization" params={{ app, organization: m.organizationId }} className="text-link font-medium">{organization.data?.name ?? m.organizationId}</Link>],
              [t("users.roles"), <Tags key="roles" items={m.roles} />],
              ...(m.organizationId ? [[t("organizations.roles"), <Tags key="organization-roles" items={m.organizationRoles} />] as [string, React.ReactNode]] : []),
              [t("machines.scopes"), <Tags key="scopes" items={m.scopes} />],
              [t("common.created"), time(m.createTime)],
              ["ID", <Copyable key="id" value={m.machineId} />],
            ]}
          />
        </Section>
        <Section
          flush
          className="self-start lg:col-span-7"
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
      </div>
      <div className="mt-6">
        <Events list={events} description={t("events.machineHint")} />
      </div>
      <Edit app={app} machine={m} open={editing} onOpenChange={setEditing} />
      <AddKey app={app} path={path} open={adding} onOpenChange={setAdding} />
      <SecretDialog value={enroll.data?.code ?? null} title={t("machines.code")} description={t("machines.codeHint", { when: relative(enroll.data?.expireTime) })} onClose={() => enroll.reset()} />
    </>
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
        {(field) => <Textarea {...field} spellCheck={false} className="min-h-32 font-mono text-[13px]" placeholder={"-----BEGIN PUBLIC KEY-----\n…"} />}
      </FormField>
      <div className="grid gap-5 sm:grid-cols-2">
        <FormField control={form.control} name="name" label={t("common.name")} description={t("machines.keyNameHint")}>
          {(field) => <Input {...field} />}
        </FormField>
        <FormField control={form.control} name="expire" label={t("machines.expires")} description={t("machines.expireHint")}>
          {(field) => <Input {...field} type="date" />}
        </FormField>
      </div>
    </FormDialog>
  );
}
