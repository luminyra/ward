import { zodResolver } from "@hookform/resolvers/zod";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { RowMenu } from "@luminyra/console/row-menu";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Input } from "@luminyra/console/ui/input";
import { When } from "@luminyra/console/when";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Building2, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api, enc, type Organization } from "@/lib/api";
import { organizationsQuery, usePages } from "@/lib/queries";
import { required } from "@/lib/schemas";

import { Rename } from "./organization-detail";

const page = getRouteApi("/apps/$app/organizations");

// Organizations lists those of the app's users, which the apps that share
// its users share too.
export function Organizations() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const list = usePages(organizationsQuery(app));
  const [renaming, setRenaming] = useState<Organization | null>(null);
  const col = columns<Organization>();
  const cols = col.columns([
    col.accessor("name", {
      header: t("common.name"),
      meta: { className: "w-1/2 max-w-0" },
      cell: ({ row: { original: o } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground" aria-hidden="true"><Building2 className="size-4" /></span>
          <Link to="/apps/$app/organizations/$organization" params={{ app, organization: o.organizationId }} className="text-link truncate font-medium">
            {o.name}
          </Link>
        </span>
      ),
    }),
    col.accessor("organizationId", { header: "ID", meta: { className: "max-sm:hidden @max-xl/table:hidden" }, cell: ({ getValue }) => <code className="font-mono text-xs text-muted-foreground">{getValue()}</code> }),
    col.accessor("createTime", { header: t("common.created"), meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      header: "",
      meta: { align: "right" },
      cell: ({ row: { original: o } }) => <RowMenu name={o.name} onEdit={() => setRenaming(o)} danger={{ label: t("common.delete"), icon: <Trash2 />, confirm: t("organizations.deleteConfirm", { name: o.name }), onSelect: () => api.post(`/v1/organizations/${enc(o.organizationId)}:delete`, {}, app) }} />,
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.organizations")} description={t("organizations.description")} actions={<Create app={app} />} />
      <Card className="py-0"><DataTable error={list.error} key={app} columns={cols} rowId={(o) => o.organizationId} cursor={list.cursor} loading={list.loading} empty={t("organizations.none")} /></Card>
      {renaming && <Rename key={renaming.organizationId} app={app} organization={renaming} open onOpenChange={(open) => !open && setRenaming(null)} />}
    </>
  );
}

function Create({ app }: { app: string }) {
  const { t } = useTranslation();
  const navigate = page.useNavigate();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ name: required.max(100) })), defaultValues: { name: "" } });
  return (
    <FormDialog
      form={form}
      trigger={<Button><Plus />{t("organizations.create")}</Button>}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset();
        setOpen(next);
      }}
      title={t("organizations.create")}
      submitLabel={t("common.create")}
      done={t("common.done")}
      onSubmit={async (v) => {
        const o = await api.post<Organization>("/v1/organizations", v, app);
        void navigate({ to: "/apps/$app/organizations/$organization", params: { app, organization: o.organizationId } });
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
    </FormDialog>
  );
}
