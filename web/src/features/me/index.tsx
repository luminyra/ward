import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { LogOut, ShieldCheck, ShieldOff } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { AccentPicker } from "@/components/accent-picker";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { CopyButton } from "@/components/copy-button";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { Copyable, Facts } from "@/components/facts";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { MemberAvatar } from "@/components/member-avatar";
import { PageHeader } from "@/components/page-header";
import { SecretDialog } from "@/components/secret-dialog";
import { Section } from "@/components/section";
import { Segmented } from "@/components/segmented";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Clip, When } from "@/components/when";
import { useSession } from "@/context/session";
import { useTheme } from "@/context/theme-provider";
import { api, enc, nameOf, type OpenSession } from "@/lib/api";
import { appsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { password, required } from "@/lib/schemas";

// Me is the operator's own account: their password, second factor and
// open sessions, and how the console looks.
export function Me() {
  const { t } = useTranslation();
  const { me } = useSession();
  return (
    <>
      <PageHeader title={t("nav.pages.me")} icon={<MemberAvatar name={nameOf(me)} />} description={nameOf(me)} />
      <div className="grid gap-6 lg:grid-cols-2">
        <Section title={t("users.profile")} action={<ChangePassword />}>
          <Facts
            items={[
              [t("users.displayName"), me.displayName],
              [t("users.email"), me.email],
              [t("users.username"), me.username],
              ["ID", <Copyable key="id" value={me.userId} />],
            ]}
          />
        </Section>
        <TwoFactor />
      </div>
      <div className="mt-6 flex flex-col gap-6">
        <Sessions />
        <Appearance />
      </div>
    </>
  );
}

function ChangePassword() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({
    resolver: zodResolver(z.object({ currentPassword: required, newPassword: password, confirm: z.string() }).refine((v) => v.newPassword === v.confirm, { path: ["confirm"], error: () => t("users.mismatch") })),
    defaultValues: { currentPassword: "", newPassword: "", confirm: "" },
  });
  return (
    <FormDialog
      form={form}
      trigger={<Button variant="outline" size="sm">{t("me.changePassword")}</Button>}
      open={open}
      onOpenChange={(next) => {
        form.reset();
        setOpen(next);
      }}
      title={t("me.changePassword")}
      description={t("me.changePasswordHint")}
      onSubmit={({ currentPassword, newPassword }) => api.post("/v1/me:changePassword", { currentPassword, newPassword })}
    >
      <FormField control={form.control} name="currentPassword" label={t("me.currentPassword")}>
        {(field) => <Input {...field} type="password" autoComplete="current-password" />}
      </FormField>
      <FormField control={form.control} name="newPassword" label={t("users.newPassword")} description={t("forms.password")}>
        {(field) => <Input {...field} type="password" autoComplete="new-password" />}
      </FormField>
      <FormField control={form.control} name="confirm" label={t("users.confirmPassword")}>
        {(field) => <Input {...field} type="password" autoComplete="new-password" />}
      </FormField>
    </FormDialog>
  );
}

// TwoFactor turns the account's authenticator on, in three steps of one
// dialog after another (the password, a first code, the recovery codes to
// keep), or off again.
function TwoFactor() {
  const { t } = useTranslation();
  const factors = useQuery({ queryKey: qk.factors(), queryFn: () => api.get<{ totp: boolean; recoveryCodesLeft: number }>("/v1/me/factors") });
  const [asking, setAsking] = useState(false);
  const [enrollment, setEnrollment] = useState<{ secret: string; uri: string } | null>(null);
  const [codes, setCodes] = useState<string[] | null>(null);
  const on = factors.data?.totp ?? false;
  const ask = useForm({ defaultValues: { password: "" } });
  const confirm = useForm({ resolver: zodResolver(z.object({ code: z.string().trim().regex(/^\d{6}$/, { error: () => t("me.codeFormat") }) })), defaultValues: { code: "" } });
  return (
    <Section title={t("me.twoFactor")} description={t("me.twoFactorHint")}>
      <ErrorAlert error={factors.error} />
      <div className="flex flex-1 flex-wrap items-center justify-between gap-3">
        <span className="flex items-center gap-3 text-sm">
          {on ? <ShieldCheck className="size-5 text-success" aria-hidden="true" /> : <ShieldOff className="size-5 text-warning" aria-hidden="true" />}
          <span className="flex flex-col">
            <span className="font-medium">{on ? t("me.twoFactorOn") : t("me.twoFactorOff")}</span>
            {on && <span className="text-xs text-muted-foreground">{t("me.codesLeft", { count: factors.data?.recoveryCodesLeft ?? 0 })}</span>}
          </span>
        </span>
        <Button variant={on ? "outline" : "default"} disabled={!factors.data} onClick={() => { ask.reset(); setAsking(true); }}>
          {on ? t("me.turnOff") : t("me.turnOn")}
        </Button>
      </div>
      <FormDialog
        form={ask}
        open={asking}
        onOpenChange={setAsking}
        destructive={on}
        title={on ? t("me.turnOff") : t("me.turnOn")}
        description={t("me.askPassword")}
        submitLabel={on ? t("me.turnOff") : t("me.next")}
        done={on ? undefined : null}
        onSubmit={async (v) => {
          if (on) return api.post("/v1/me:disableTotp", v);
          confirm.reset();
          setEnrollment(await api.post<{ secret: string; uri: string }>("/v1/me:enrollTotp", v));
        }}
      >
        <FormField control={ask.control} name="password" label={t("me.currentPassword")}>
          {(field) => <Input {...field} type="password" autoComplete="current-password" />}
        </FormField>
      </FormDialog>
      <FormDialog
        form={confirm}
        open={enrollment !== null}
        onOpenChange={(open) => !open && setEnrollment(null)}
        title={t("me.scan")}
        description={t("me.scanHint")}
        submitLabel={t("me.turnOn")}
        done={null}
        onSubmit={async (v) => setCodes((await api.post<{ codes: string[] }>("/v1/me:confirmTotp", v)).codes)}
      >
        <div className="flex items-center gap-2">
          <code className="min-w-0 flex-1 rounded-lg border bg-muted px-3 py-2.5 font-mono text-[13px] break-all">{enrollment?.secret}</code>
          <CopyButton value={enrollment?.secret ?? ""} />
        </div>
        <a href={enrollment?.uri} className="text-link self-start text-sm font-medium">{t("me.openApp")}</a>
        <FormField control={confirm.control} name="code" label={t("me.code")}>
          {(field) => <Input {...field} inputMode="numeric" autoComplete="one-time-code" maxLength={6} placeholder="123456" />}
        </FormField>
      </FormDialog>
      <SecretDialog value={codes?.join("\n") ?? null} title={t("me.codes")} description={t("me.codesHint")} onClose={() => setCodes(null)} />
    </Section>
  );
}

// Sessions are where the operator is signed in, in every app that shares
// the console's users.
function Sessions() {
  const { t } = useTranslation();
  const { signOut } = useSession();
  const apps = useQuery(appsQuery).data ?? [];
  const list = useQuery({ queryKey: qk.sessions(), queryFn: () => api.get<{ sessions: OpenSession[] }>("/v1/me/sessions").then((r) => r.sessions ?? []) });
  const end = useMutation({ mutationFn: (s: OpenSession) => api.post(`/v1/me/sessions/${enc(s.sessionId)}:revoke`) });
  const col = columns<OpenSession>();
  const cols = col.columns([
    col.accessor("appId", {
      header: t("me.where"),
      cell: ({ row: { original: s } }) => (
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{s.singleSignOn ? t("me.signOn") : (apps.find((a) => a.appId === s.appId)?.name ?? s.appId.slice(0, 8))}</span>
          {s.current && <Badge variant="outline">{t("me.current")}</Badge>}
        </span>
      ),
    }),
    col.accessor("userAgent", { header: t("events.client"), meta: { className: "max-md:hidden" }, cell: ({ row: { original: s } }) => <Clip max="max-w-72" className="text-xs text-muted-foreground">{s.device?.name || s.userAgent || "—"}</Clip> }),
    col.accessor("ipAddress", { header: t("events.address"), cell: ({ getValue }) => <span className="font-mono text-xs text-muted-foreground">{getValue() || "—"}</span> }),
    col.accessor("lastUsedTime", { header: t("me.lastUsed"), cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: s } }) => (s.current ? null : <Button size="sm" variant="quietDanger" disabled={end.isPending} onClick={() => end.mutate(s)}>{t("me.end")}</Button>),
    }),
  ]);
  return (
    <Section
      flush
      title={t("me.sessions")}
      description={t("me.sessionsHint")}
      action={<ConfirmDialog trigger={<Button size="sm" variant="outline"><LogOut />{t("me.endAll")}</Button>} description={t("me.endAllConfirm")} confirmLabel={t("me.endAll")} onConfirm={() => api.post("/v1/me/sessions:revokeAll")} onDone={signOut} />}
    >
      <ErrorAlert error={list.error} className="mx-6 mb-4 w-auto" />
      <DataTable columns={cols} rowId={(s) => s.sessionId} data={list.data} loading={list.isLoading} />
    </Section>
  );
}

// Appearance is how the console looks in this browser: the scheme and the
// theme color.
function Appearance() {
  const { t } = useTranslation();
  const { theme, setTheme } = useTheme();
  const schemes = [
    { value: "system" as const, label: t("nav.system") },
    { value: "light" as const, label: t("nav.light") },
    { value: "dark" as const, label: t("nav.dark") },
  ];
  return (
    <Section title={t("nav.appearance")} description={t("accent.description")}>
      <div className="flex flex-col gap-6 md:flex-row md:items-end md:gap-12">
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium">{t("accent.scheme")}</span>
          <Segmented items={schemes} value={theme} label={t("accent.scheme")} onChange={(v) => setTheme(v)} />
        </div>
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium">{t("accent.label")}</span>
          <AccentPicker />
        </div>
      </div>
    </Section>
  );
}
