import { zodResolver } from "@hookform/resolvers/zod";
import { useHost } from "@luminyra/console/embed";
import { Copyable, Facts } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { FormSection } from "@luminyra/console/form-section";
import { time } from "@luminyra/console/lib/format";
import { PageHeader } from "@luminyra/console/page-header";
import { Row, Settings } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { useSession } from "@/context/session";
import { api, type App, appPath } from "@/lib/api";
import { appsQuery, useApp } from "@/lib/queries";
import { required } from "@/lib/schemas";

import { Icon } from "./icon";

const page = getRouteApi("/apps/$app/settings");

// General is an app's name and icon, whom it shares users with, and its deletion.
export function General() {
  const { t } = useTranslation();
  const app = useApp(page.useParams().app);
  const apps = useQuery(appsQuery).data ?? [];
  const { config } = useSession();
  if (!app) return null;
  const sharing = apps.filter((a) => a.poolId === app.poolId && a.appId !== app.appId);
  const isConsole = app.appId === config.client_id;
  return (
    <div key={app.appId}>
      <PageHeader title={t("nav.pages.settings")} description={app.name} />
      <Settings>
        <Name app={app} />
        <Icon app={app} />
        <Row title={t("settings.about")}>
          <Facts
            items={[
              [t("settings.appId"), <Copyable key="id" value={app.appId} />],
              [t("settings.sharing"), sharing.length > 0 ? <span key="sharing" className="flex flex-wrap gap-x-3">{sharing.map((a) => <Link key={a.appId} to="/apps/$app/settings" params={{ app: a.appId }} className="text-link font-medium">{a.name}</Link>)}</span> : t("settings.notShared")],
              [t("common.created"), time(app.createTime)],
            ]}
          />
        </Row>
        <Row title={t("settings.delete")} description={t(isConsole ? "settings.deleteConsole" : sharing.length > 0 ? "settings.deleteShared" : "settings.deleteHint")}>
          <Delete app={app} disabled={isConsole} />
        </Row>
      </Settings>
    </div>
  );
}

function Name({ app }: { app: App }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(z.object({ name: required })), values: { name: app.name } });
  return (
    <FormSection form={form} title={t("settings.name")} description={t("apps.nameHint")} onSubmit={(v) => api.post(appPath(app.appId, ":rename"), v)}>
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
    </FormSection>
  );
}

// Delete asks for the app's name, as ward does.
function Delete({ app, disabled }: { app: App; disabled: boolean }) {
  const { t } = useTranslation();
  const navigate = page.useNavigate();
  const host = useHost();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ name: z.string().refine((v) => v === app.name, { error: () => t("settings.nameDiffers") }) })), defaultValues: { name: "" } });
  return (
    <FormDialog
      form={form}
      destructive
      trigger={<Button variant="destructive" disabled={disabled}><Trash2 />{t("settings.delete")}</Button>}
      open={open}
      onOpenChange={(next) => {
        form.reset();
        setOpen(next);
      }}
      title={t("settings.deleteTitle", { name: app.name })}
      description={t("settings.deleteAsk", { name: app.name })}
      submitLabel={t("settings.delete")}
      done={t("common.done")}
      onSubmit={async (v) => {
        await api.post(appPath(app.appId, ":delete"), { confirmName: v.name });
        await navigate({ to: "/apps" });
        host?.pickApp("");
      }}
    >
      <FormField control={form.control} name="name" label={t("settings.name")}>
        {(field) => <Input {...field} autoComplete="off" />}
      </FormField>
    </FormDialog>
  );
}
