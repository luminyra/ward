import { zodResolver } from "@hookform/resolvers/zod";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Building2, Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { When } from "@/components/when";
import { api, type Organization } from "@/lib/api";
import { organizationsQuery, usePages } from "@/lib/queries";
import { required } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/organizations");

// Organizations lists those of the app's users, which the apps that share
// its users share too.
export function Organizations() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const list = usePages(organizationsQuery(app));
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
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.organizations")} description={t("organizations.description")} actions={<Create app={app} />} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">{!list.error && <DataTable key={app} columns={cols} rowId={(o) => o.organizationId} cursor={list.cursor} loading={list.loading} empty={t("organizations.none")} />}</Card>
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
