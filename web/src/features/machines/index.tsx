import { zodResolver } from "@hookform/resolvers/zod";
import { StateBar, type StateTone } from "@luminyra/console/charts/state-bar";
import { ComboboxDropdown } from "@luminyra/console/combobox-dropdown";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { TagInput } from "@luminyra/console/tag-input";
import { Tags } from "@luminyra/console/tags";
import { Badge } from "@luminyra/console/ui/badge";
import { RowMenu } from "@luminyra/console/row-menu";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Input } from "@luminyra/console/ui/input";
import { When } from "@luminyra/console/when";
import { useInfiniteQuery, useMutation } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Ban, CircleCheck, Clock, KeyRound, type LucideIcon, Plus, Power, Trash2, X } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { MachineIcon } from "@/components/icons";
import { UserName, UserPicker } from "@/components/user-name";
import { api, enc, type Machine } from "@/lib/api";
import { splitList } from "@/lib/lines";
import { lastKey, machineState, machineStates, type MachineStanding } from "@/lib/machine-state";
import { machinesQuery, organizationsQuery, usePages } from "@/lib/queries";
import { required } from "@/lib/schemas";
import { i18n } from "@/lib/text";

const page = getRouteApi("/apps/$app/machines");

// Machines lists an app's machines: agents, bots and jobs that sign in
// with a key of their own.
export function Machines() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const list = usePages(machinesQuery(app));
  const [only, setOnly] = useState<MachineStanding | null>(null);
  const all = list.cursor.pages.flat();
  const count = (s: MachineStanding) => all.filter((m) => machineState(m) === s).length;
  const act = useMutation({ mutationFn: ({ id, verb }: { id: string; verb: "enable" | "disable" }) => api.post(`/v1/machines/${enc(id)}:${verb}`, {}, app) });
  const col = columns<Machine>();
  const cols = col.columns([
    col.accessor("displayName", {
      header: t("common.name"),
      meta: { className: "w-[38%] max-w-0" },
      cell: ({ row: { original: m } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <MachineIcon kind={m.kind} />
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
    col.display({ id: "keys", header: t("machines.lasts"), cell: ({ row: { original: m } }) => <Lasts machine={m} /> }),
    col.display({ id: "state", header: t("common.state"), meta: { aside: true }, cell: ({ row: { original: m } }) => <Standing machine={m} /> }),
    col.accessor("createTime", { header: t("common.created"), meta: { align: "right", className: "max-sm:hidden" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      header: "",
      meta: { align: "right" },
      cell: ({ row: { original: m } }) => {
        const verb = m.disabled ? "enable" : "disable";
        return (
          <RowMenu
            name={m.displayName}
            actions={[{ label: t(`common.${verb}`), icon: m.disabled ? <Power /> : <Ban />, disabled: act.isPending, onSelect: () => act.mutate({ id: m.machineId, verb }) }]}
            danger={{ label: t("common.delete"), icon: <Trash2 />, confirm: t("machines.deleteConfirm", { name: m.displayName }), onSelect: () => api.post(`/v1/machines/${enc(m.machineId)}:delete`, {}, app) }}
          />
        );
      },
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.machines")} description={t("machines.description")} actions={<Create app={app} />} />
      <Card className="gap-0 py-0">
        {all.length > 0 && (
          <div className="border-b px-4 py-4 sm:px-5">
            <StateBar label={t("machines.states.label")} parts={machineStates.map((s) => ({ key: s, label: t(`machines.states.${s}`), count: count(s), tone: tones[s], icon: icons[s], onOpen: () => setOnly(only === s ? null : s) }))}>
              <p className="text-sm font-medium">{t(list.cursor.hasMore ? "machines.states.loaded" : "machines.states.all", { count: all.length })}</p>
            </StateBar>
            {only && (
              <p className="mt-3 flex flex-wrap items-center gap-2 text-sm">
                {t("machines.states.only", { state: t(`machines.states.${only}`) })}
                <Button size="sm" variant="outline" onClick={() => setOnly(null)}>
                  <X />
                  {t("machines.states.showAll")}
                </Button>
              </p>
            )}
          </div>
        )}
        {only ? <DataTable key={only} columns={cols} rowId={(m) => m.machineId} data={all.filter((m) => machineState(m) === only)} empty={t("machines.states.noneSuch")} /> : <DataTable error={list.error} key={app} columns={cols} rowId={(m) => m.machineId} cursor={list.cursor} loading={list.loading} empty={t("machines.none")} />}
      </Card>
    </>
  );
}

const tones: Record<MachineStanding, Exclude<StateTone, "info">> = { ok: "ok", expiring: "warn", expired: "bad", noKey: "warn", disabled: "off" };
const icons: Record<MachineStanding, LucideIcon> = { ok: CircleCheck, expiring: Clock, expired: KeyRound, noKey: KeyRound, disabled: Ban };
const badges = { ok: "success", warn: "warning", bad: "destructive", off: "secondary" } as const;

// Standing says whether a machine can sign in, and if not why.
export function Standing({ machine }: { machine: Machine }) {
  const { t } = useTranslation();
  const s = machineState(machine);
  return <Badge variant={badges[tones[s]]}>{t(`machines.states.${s}`)}</Badge>;
}

// Lasts is how long the machine's keys carry it.
function Lasts({ machine }: { machine: Machine }) {
  const { t } = useTranslation();
  const key = lastKey(machine);
  if (!key) return <span className="text-muted-foreground">{t("machines.noKey")}</span>;
  return (
    <span className="flex flex-col">
      {key.expireTime ? <When value={key.expireTime} ago /> : <span>{t("machines.neverExpires")}</span>}
      <span className="text-xs text-muted-foreground tabular-nums">{t("machines.keyCount", { count: machine.keys.length })}</span>
    </span>
  );
}

const schema = z.object({
  displayName: required.max(100),
  kind: z.string().regex(/^[a-z][a-z0-9_-]{0,31}$/, { error: () => i18n.t("machines.kindFormat") }),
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
