import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormField } from "@luminyra/console/form-field";
import { FormSection } from "@luminyra/console/form-section";
import { PageHeader } from "@luminyra/console/page-header";
import { Settings } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Textarea } from "@luminyra/console/ui/textarea";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { cn } from "cn";
import { RotateCcw } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api, type App, appPath, type MailTemplate } from "@/lib/api";
import { useApp } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { required, url } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/mail");

// The placeholders an email may use, beyond the app and the address.
const extras: Record<string, string[]> = {
  verify_email: ["Link", "LinkHours"],
  reset_password: ["Link", "LinkHours"],
  change_email: ["Link", "LinkHours"],
  email_change_requested: ["NewEmail"],
  email_changed: ["NewEmail"],
  verification_code: ["Code", "CodeMinutes"],
};

// MailTemplates words the emails an app's users get, and says which of the
// app's pages their links open.
export function MailTemplates() {
  const { t } = useTranslation();
  const id = page.useParams().app;
  const app = useApp(id);
  const list = useQuery({ queryKey: qk.mail(id), queryFn: () => api.get<{ templates: MailTemplate[] }>(appPath(id, "/mailTemplates")).then((r) => r.templates ?? []) });
  const [picked, setPicked] = useState("verify_email");
  const template = list.data?.find((m) => m.name === picked) ?? list.data?.[0];
  if (!app) return null;
  return (
    <div key={id}>
      <PageHeader title={t("nav.pages.mail")} description={t("mail.description")} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Settings>
        {template ? <Edit key={template.name} app={id} template={template} aside={<Templates items={list.data ?? []} picked={template.name} onPick={setPicked} />} /> : !list.error && <Skeleton className="my-8 h-96 rounded-2xl" />}
        <Links app={app} />
      </Settings>
    </div>
  );
}

// Templates picks the email to edit.
function Templates({ items, picked, onPick }: { items: MailTemplate[]; picked: string; onPick: (name: string) => void }) {
  const { t } = useTranslation();
  const name = (m: MailTemplate) => t(`mail.names.${m.name as "verify_email"}`);
  return (
    <>
      <SelectDropdown className="mt-4 w-full lg:hidden" aria-label={t("mail.templates")} value={picked} onChange={onPick} items={items.map((m) => ({ value: m.name, label: name(m), detail: m.custom ? t("mail.custom") : undefined }))} />
      <ul className="mt-4 -ml-3 hidden flex-col gap-0.5 lg:flex">
        {items.map((m) => (
          <li key={m.name}>
            <button type="button" aria-current={m.name === picked} onClick={() => onPick(m.name)} className={cn("flex min-h-9 w-full items-center justify-between gap-2 rounded-lg px-3 text-left text-sm outline-ring transition-colors hover:bg-muted focus-visible:outline-2", m.name === picked && "bg-brand-wash font-medium text-brand-ink hover:bg-brand-wash")}>
              {name(m)}
              {m.custom && <Badge variant="outline">{t("mail.custom")}</Badge>}
            </button>
          </li>
        ))}
      </ul>
    </>
  );
}

function Edit({ app, template: m, aside }: { app: string; template: MailTemplate; aside: ReactNode }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(z.object({ subject: required.max(200), text: z.string().trim().min(1).max(10000) })), values: { subject: m.subject, text: m.text } });
  const path = appPath(app, `/mailTemplates/${m.name}`);
  return (
    <FormSection form={form} aside={aside} title={t(`mail.names.${m.name as "verify_email"}`)} description={t(m.custom ? "mail.customHint" : "mail.defaultHint")} onSubmit={(v) => api.post(`${path}:set`, v)}>
      <FormField control={form.control} name="subject" label={t("mail.subject")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField
        control={form.control}
        name="text"
        label={t("mail.text")}
        description={
          <span className="flex flex-wrap items-center gap-1.5">
            {t("mail.placeholders")}
            {["AppName", "To", ...(extras[m.name] ?? [])].map((x) => (
              <code key={x} className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{`{{.${x}}}`}</code>
            ))}
          </span>
        }
      >
        {(field) => <Textarea {...field} className="min-h-60 font-mono text-[13px] leading-relaxed" />}
      </FormField>
      {m.custom && (
        <ConfirmDialog trigger={<Button type="button" variant="quiet" size="sm" className="self-start"><RotateCcw />{t("mail.reset")}</Button>} description={t("mail.resetConfirm")} confirmLabel={t("mail.reset")} onConfirm={() => api.post(`${path}:reset`)} />
      )}
    </FormSection>
  );
}

function Links({ app }: { app: App }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(z.object({ verifyEmailUrl: url, resetPasswordUrl: url, changeEmailUrl: url })), values: { verifyEmailUrl: app.verifyEmailUrl, resetPasswordUrl: app.resetPasswordUrl, changeEmailUrl: app.changeEmailUrl } });
  return (
    <FormSection form={form} title={t("mail.links")} description={t("mail.linksHint")} onSubmit={(v) => api.post(appPath(app.appId, ":setEmailLinks"), v)}>
        {(["verifyEmailUrl", "resetPasswordUrl", "changeEmailUrl"] as const).map((name) => (
          <FormField key={name} control={form.control} name={name} label={t(`mail.${name}`)}>
            {(field) => <Input {...field} type="url" placeholder={t("mail.wardPage")} />}
          </FormField>
        ))}
    </FormSection>
  );
}
