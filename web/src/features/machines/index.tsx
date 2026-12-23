import { zodResolver } from "@hookform/resolvers/zod";
import { useInfiniteQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import i18next from "i18next";
import { Bot, Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ComboboxDropdown } from "@/components/combobox-dropdown";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { TagInput } from "@/components/tag-input";
import { Tags } from "@/components/tags";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { UserName, UserPicker } from "@/components/user-name";
import { When } from "@/components/when";
import { api, type Machine } from "@/lib/api";
import { splitList } from "@/lib/lines";
import { machinesQuery, organizationsQuery, usePages } from "@/lib/queries";
import { required } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/machines");

// Machines lists an app's machines: agents, bots and jobs that sign in
// with a key of their own.
export function Machines() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const list = usePages(machinesQuery(app));
  const col = columns<Machine>();
  const cols = col.columns([
    col.accessor("displayName", {
      header: t("common.name"),
      meta: { className: "w-[38%] max-w-0" },
      cell: ({ row: { original: m } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground" aria-hidden="true"><Bot className="size-4" /></span>
          <span className="flex min-w-0 flex-col">
            <Link to="/apps/$app/machines/$machine" params={{ app, machine: m.machineId }} className="text-link truncate font-medium">
              {m.displayName}
            </Link>
            <span className="text-xs text-muted-foreground">{m.kind}</span>
          </span>
        </span>
      ),
    }),
    col.accessor("ownerUserId", { header: t("machines.owner"), meta: { className: "w-[24%] max-w-0 @max-[52rem]/table:hidden" }, cell: ({ getValue }) => (getValue() ? <UserName app={app} id={getValue()} /> : <span className="text-muted-foreground">{t("machines.backend")}</span>) }),
    col.accessor("scopes", { header: t("machines.scopes"), meta: { className: "@max-[52rem]/table:hidden" }, cell: ({ getValue }) => <Tags items={getValue()} /> }),
    col.display({ id: "keys", header: t("machines.keys"), cell: ({ row: { original: m } }) => <span className={m.keys.length ? "tabular-nums" : "text-warning"}>{m.keys.length || t("machines.noKey")}</span> }),
    col.accessor("disabled", { header: t("common.state"), meta: { aside: true }, cell: ({ getValue }) => <MachineState disabled={getValue()} /> }),
    col.accessor("createTime", { header: t("common.created"), meta: { align: "right", className: "max-sm:hidden" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.machines")} description={t("machines.description")} actions={<Create app={app} />} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">{!list.error && <DataTable key={app} columns={cols} rowId={(m) => m.machineId} cursor={list.cursor} loading={list.loading} empty={t("machines.none")} />}</Card>
    </>
  );
}

export function MachineState({ disabled }: { disabled: boolean }) {
  const { t } = useTranslation();
  return disabled ? <Badge variant="destructive">{t("users.disabled")}</Badge> : <Badge variant="success">{t("users.active")}</Badge>;
}

const schema = z.object({
  displayName: required.max(100),
  kind: z.string().regex(/^[a-z][a-z0-9_-]{0,31}$/, { error: () => i18next.t("machines.kindFormat") }),
  owner: z.string(),
  organization: z.string(),
  roles: z.string(),
  organizationRoles: z.string(),
  scopes: z.string(),
});

const blank = { displayName: "", kind: "agent", owner: "", organization: "", roles: "", organizationRoles: "", scopes: "" };

function Create({ app }: { app: string }) {
  const { t } = useTranslation();
  const navigate = page.useNavigate();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: blank });
  const organizations = useInfiniteQuery({ ...organizationsQuery(app), enabled: open });
  const items = organizations.data?.pages.flatMap((p) => p.items).map((o) => ({ value: o.organizationId, label: o.name })) ?? [];
  const inOrganization = form.watch("organization") !== "";
  return (
    <FormDialog
      form={form}
      trigger={<Button><Plus />{t("machines.create")}</Button>}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(blank);
        setOpen(next);
      }}
      title={t("machines.create")}
      description={t("machines.createHint")}
      submitLabel={t("common.create")}
      done={t("common.done")}
      onSubmit={async (v) => {
        const m = await api.post<Machine>("/v1/machines", { displayName: v.displayName, kind: v.kind, ownerUserId: v.owner, organizationId: v.organization, roles: splitList(v.roles), organizationRoles: v.organization ? splitList(v.organizationRoles) : [], scopes: splitList(v.scopes) }, app);
        void navigate({ to: "/apps/$app/machines/$machine", params: { app, machine: m.machineId } });
      }}
    >
      <div className="grid gap-5 sm:grid-cols-[2fr_1fr]">
        <FormField control={form.control} name="displayName" label={t("common.name")}>
          {(field) => <Input {...field} />}
        </FormField>
        <FormField control={form.control} name="kind" label={t("machines.kind")}>
          {(field) => <Input {...field} list="machine-kinds" />}
        </FormField>
        <datalist id="machine-kinds">
          {["agent", "bot", "executor"].map((k) => <option key={k} value={k} />)}
        </datalist>
      </div>
      <FormField control={form.control} name="owner" label={t("machines.owner")} description={t("machines.ownerHint")}>
        {({ id, value, onChange, "aria-invalid": invalid }) => <UserPicker id={id} app={app} value={value} onChange={onChange} aria-invalid={invalid} />}
      </FormField>
      <FormField control={form.control} name="scopes" label={t("machines.scopes")} description={t("machines.scopesHint")}>
        {(field) => <TagInput {...field} mono placeholder="tasks.run" />}
      </FormField>
      <FormField control={form.control} name="roles" label={t("users.roles")}>
        {(field) => <TagInput {...field} mono placeholder="editor" />}
      </FormField>
      {items.length > 0 && (
        <FormField control={form.control} name="organization" label={t("machines.organization")}>
          {({ id, value, onChange }) => <ComboboxDropdown id={id} items={items} value={value} onChange={onChange} placeholder={t("machines.noOrganization")} />}
        </FormField>
      )}
      {inOrganization && (
        <FormField control={form.control} name="organizationRoles" label={t("organizations.roles")}>
          {(field) => <TagInput {...field} mono />}
        </FormField>
      )}
    </FormDialog>
  );
}
