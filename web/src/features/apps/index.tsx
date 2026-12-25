import { zodResolver } from "@hookform/resolvers/zod";
import { AppMark } from "@luminyra/console/app-mark";
import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { color } from "@luminyra/console/lib/chart-colors";
import { columns } from "@luminyra/console/lib/table";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { PageHeader } from "@luminyra/console/page-header";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Field, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Switch } from "@luminyra/console/ui/switch";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useRef } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { z } from "zod";

import { Ways } from "@/components/icons";
import { useSession } from "@/context/session";
import { api, type App, appPath } from "@/lib/api";
import { appsQuery, useAppMark } from "@/lib/queries";
import { required } from "@/lib/schemas";
import { type Pool, poolsOf } from "@/lib/sign-in-flow";

const page = getRouteApi("/apps");

// Apps lists the apps that sign their users in with ward.
export function Apps() {
  const { t } = useTranslation();
  const { config } = useSession();
  const list = useQuery(appsQuery);
  const mark = useAppMark();
  const pools = poolsOf(list.data ?? []);
  const col = columns<App>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      meta: { className: "w-[42%] max-w-0" },
      cell: ({ row: { original: a } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <AppMark {...mark(a)} beside />
          <span className="flex min-w-0 flex-col">
            <span className="flex min-w-0 items-center gap-2">
              <Link to="/apps/$app/users" params={{ app: a.appId }} className="text-link truncate font-medium">
                {a.name}
              </Link>
              {a.appId === config.client_id && <Badge variant="outline">{t("apps.console")}</Badge>}
            </span>
            <code className="truncate font-mono text-xs text-muted-foreground">{a.appId}</code>
          </span>
        </span>
      ),
    }),
    col.display({ id: "signIn", header: t("apps.signIn"), meta: { className: "max-sm:hidden" }, cell: ({ row: { original: a } }) => <Ways app={a} /> }),
    col.display({
      id: "pool",
      header: t("apps.sharesWith"),
      meta: { className: "@max-[52rem]/table:hidden" },
      cell: ({ row: { original: a } }) => <SharesWith pool={pools.find((p) => p.id === a.poolId)} app={a} />,
    }),
    col.display({ id: "signUp", header: t("signIn.signUpTitle"), meta: { className: "whitespace-nowrap max-sm:hidden" }, cell: ({ row: { original: a } }) => <Badge variant={a.signUp.length > 0 ? "success" : "secondary"}>{t(a.signUp.length > 0 ? "apps.signUpOpen" : "apps.signUpClosed")}</Badge> }),
    col.accessor("createTime", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.created")} />, sortFn: "datetime", meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.apps")} description={t("apps.description")} actions={<CreateApp apps={list.data ?? []} />} />
      <Card className="py-0">
        <DataTable error={list.error} columns={cols} rowId={(a) => a.appId} data={list.data} loading={list.isPending} search={t("common.search")} empty={t("apps.none")} />
      </Card>
    </>
  );
}

// SharesWith is the users an app signs in, in the color the overview draws
// them in, and the apps that sign in the same.
function SharesWith({ pool, app }: { pool?: Pool; app: App }) {
  const { t } = useTranslation();
  const others = pool?.apps.filter((b) => b.appId !== app.appId) ?? [];
  return (
    <span className="flex items-center gap-2 whitespace-nowrap text-muted-foreground">
      <EntityIcon kind="segment" color={pool && color(pool.slot)} />
      {others.length ? others.map((b) => b.name).join(t("common.listComma")) : t("apps.ownUsers")}
    </span>
  );
}

const schema = z.object({ name: required, share: z.string(), open: z.boolean() });

function CreateApp({ apps }: { apps: App[] }) {
  const { t } = useTranslation();
  const { create } = page.useSearch();
  const navigate = page.useNavigate();
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { name: "", share: "own", open: false } });
  // The dialog's being open lives in the URL, so other pages can open it.
  useResetOn(create, (open) => open && form.reset());
  // Once there is an app, its page opens instead of the list.
  const created = useRef(false);
  const setOpen = (open: boolean) => {
    if (created.current) return;
    void navigate({ to: "/apps", search: open ? { create: 1 } : {}, replace: true });
  };
  return (
    <FormDialog
      form={form}
      trigger={<Button><Plus />{t("apps.create")}</Button>}
      open={create === 1}
      onOpenChange={setOpen}
      title={t("apps.create")}
      description={t("apps.createHint")}
      submitLabel={t("common.create")}
      done={t("common.done")}
      onSubmit={async (v) => {
        const app = await api.post<App>("/v1/apps", { name: v.name, shareUsersWith: v.share === "own" ? "" : v.share });
        created.current = true;
        // The app is there whether or not this works; its page shows which.
        if (!v.open) await api.post(appPath(app.appId, ":setSignUp"), { identifiers: [] }).catch((e: Error) => toast.error(e.message));
        void navigate({ to: "/apps/$app/sign-in", params: { app: app.appId } });
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")} description={t("apps.nameHint")}>
        {(field) => <Input {...field} />}
      </FormField>
      {apps.length > 0 && (
        <FormField control={form.control} name="share" label={t("apps.users")} description={t("apps.shareHint")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "own", label: t("apps.ownUsers") }, ...apps.map((a) => ({ value: a.appId, label: t("apps.shareWith", { name: a.name }) }))]} />}
        </FormField>
      )}
      <FormField control={form.control} name="open" description={t("apps.openHint")}>
        {({ value, onChange, id }) => (
          <Field orientation="horizontal">
            <Switch id={id} checked={value} onCheckedChange={onChange} />
            <FieldLabel htmlFor={id}>{t("apps.open")}</FieldLabel>
          </Field>
        )}
      </FormField>
    </FormDialog>
  );
}
