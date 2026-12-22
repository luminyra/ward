import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Ban, Building2, LockKeyhole, Power, ShieldOff, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { Events } from "@/components/events";
import { Copyable, Facts } from "@/components/facts";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { FormSection } from "@/components/form-section";
import { MemberAvatar } from "@/components/member-avatar";
import { PageHeader } from "@/components/page-header";
import { RowMenu } from "@/components/row-menu";
import { Section, Settings } from "@/components/section";
import { Tags } from "@/components/tags";
import { TagInput } from "@/components/tag-input";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { When } from "@/components/when";
import { useSession } from "@/context/session";
import { Known, UserState } from "@/features/users";
import { type Access, api, appPath, enc, type Identity, nameOf, type User } from "@/lib/api";
import { joinList, splitList } from "@/lib/lines";
import { useApp, usePages, userEventsQuery, userQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { password } from "@/lib/schemas";
import { time } from "@/lib/format";

const page = getRouteApi("/apps/$app/users/$user");

// UserDetail is one user of an app: who they are, what they may do, and
// what happened to their account.
export function UserDetail() {
  const { t } = useTranslation();
  const { app, user } = page.useParams();
  const navigate = page.useNavigate();
  const { me, config } = useSession();
  const settings = useApp(app);
  const u = useQuery(userQuery(app, user));
  const access = useQuery({ queryKey: qk.access(app, user), queryFn: () => api.get<Access>(`/v1/users/${enc(user)}/access`, undefined, app) });
  const events = usePages(userEventsQuery(app, user));
  const [setting, setSetting] = useState(false);
  const [confirm, setConfirm] = useState<"disable" | "resetFactors" | null>(null);
  const act = (verb: string) => api.post(appPath(app, `/users/${enc(user)}:${verb}`));
  const enable = useMutation({ mutationFn: () => act("enable") });
  if (u.isError) return <ErrorAlert error={u.error} />;
  if (!u.data) return <Skeleton className="h-64" />;
  const who = u.data;
  const name = nameOf(who);
  const self = user === me.userId;
  return (
    <>
      <PageHeader
        title={name}
        icon={<MemberAvatar name={name} />}
        description={<span className="inline-flex items-center gap-2"><UserState disabled={who.disabled} />{self && t("users.you")}</span>}
        actions={
          <>
            <Button variant="outline" onClick={() => setSetting(true)}>
              <LockKeyhole />
              {t("users.setPassword")}
            </Button>
            <RowMenu
              size="default"
              name={name}
              actions={[
                who.disabled ? { label: t("common.enable"), icon: <Power />, onSelect: () => enable.mutate() } : { label: t("common.disable"), icon: <Ban />, disabled: self, onSelect: () => setConfirm("disable") },
                { label: t("users.resetFactors"), icon: <ShieldOff />, onSelect: () => setConfirm("resetFactors") },
              ]}
              danger={{ label: t("common.delete"), icon: <Trash2 />, disabled: self, confirm: t("users.deleteConfirm", { name }), onSelect: async () => { await act("delete"); void navigate({ to: "/apps/$app/users", params: { app } }); } }}
            />
          </>
        }
      />
      <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-2">
        <Section title={t("users.profile")}>
          <Facts
            items={[
              [t("users.displayName"), who.displayName],
              [t("users.email"), who.email && <Known key="email" value={who.email} verified={who.emailVerified} />],
              [t("users.username"), who.username],
              [t("users.phone"), who.phone && <Known key="phone" value={who.phone} verified={who.phoneVerified} />],
              [t("common.created"), time(who.createTime)],
              ["ID", <Copyable key="id" value={who.userId} />],
            ]}
          />
        </Section>
        <div className="flex min-w-0 flex-col gap-6">
          <Section title={t("nav.pages.organizations")} description={t("users.organizationsHint")}>
            {access.data?.organizations.length ? (
              <ul className="flex flex-col gap-2">
                {access.data.organizations.map(({ organization: o, roles }) => (
                  <li key={o.organizationId} className="flex flex-wrap items-center gap-3 rounded-xl border p-3 text-sm">
                    <Building2 className="size-4 text-muted-foreground" aria-hidden="true" />
                    <Link to="/apps/$app/organizations/$organization" params={{ app, organization: o.organizationId }} className="text-link font-medium">
                      {o.name}
                    </Link>
                    <span className="ml-auto"><Tags items={roles} /></span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-sm text-muted-foreground">{t("users.noOrganizations")}</p>
            )}
          </Section>
          <Identities app={app} user={user} />
        </div>
      </div>
      <div className="mt-8">
        <Settings>
          {access.data ? <Roles app={app} name={settings?.name ?? ""} user={user} roles={access.data.roles} console={app === config.client_id} /> : access.error ? <ErrorAlert error={access.error} /> : <Skeleton className="my-8 h-32 rounded-2xl" />}
        </Settings>
        <Events list={events} description={t("events.userHint")} />
      </div>
      <SetPassword app={app} user={who} open={setting} onOpenChange={setSetting} />
      <ConfirmDialog open={confirm !== null} onOpenChange={(open) => !open && setConfirm(null)} description={t(confirm === "resetFactors" ? "users.resetFactorsConfirm" : "users.disableConfirm", { name })} confirmLabel={t(confirm === "resetFactors" ? "users.resetFactors" : "common.disable")} onConfirm={() => act(confirm!)} />
    </>
  );
}

function Roles({ app, name, user, roles, console: isConsole }: { app: string; name: string; user: string; roles: string[]; console: boolean }) {
  const { t } = useTranslation();
  const form = useForm({ values: { roles: joinList(roles) } });
  return (
    <FormSection form={form} title={t("users.roles")} description={t("users.rolesHint", { name })} onSubmit={(v) => api.post(`/v1/users/${enc(user)}:setRoles`, { roles: splitList(v.roles) }, app)}>
      <FormField control={form.control} name="roles" label={t("users.roles")} description={isConsole ? t("users.consoleRoles") : t("users.rolesFormat")}>
        {(field) => <TagInput {...field} mono placeholder="editor" suggestions={isConsole ? [{ value: "ward.admin" }] : []} />}
      </FormField>
    </FormSection>
  );
}

function Identities({ app, user }: { app: string; user: string }) {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: qk.identities(app, user), queryFn: () => api.get<{ identities: Identity[] }>(appPath(app, `/users/${enc(user)}/identities`)).then((r) => r.identities ?? []) });
  const col = columns<Identity>();
  const cols = col.columns([
    col.accessor("provider", { header: t("providers.provider"), cell: ({ getValue }) => <span className="font-medium">{getValue()}</span> }),
    col.accessor("email", { header: t("users.account"), cell: ({ row: { original: i } }) => <span className="break-all text-muted-foreground">{i.email || i.subject}</span> }),
    col.accessor("createTime", { header: t("users.linked"), meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
  ]);
  if (list.data?.length === 0) {
    return (
      <Section title={t("users.identities")} description={t("users.identitiesHint")}>
        <p className="text-sm text-muted-foreground">{t("users.noIdentities")}</p>
      </Section>
    );
  }
  return (
    <Section flush title={t("users.identities")} description={t("users.identitiesHint")}>
      <ErrorAlert error={list.error} className="mx-6 mb-4 w-auto" />
      <DataTable columns={cols} rowId={(i) => i.identityId} data={list.data} loading={list.isLoading} />
    </Section>
  );
}

function SetPassword({ app, user, open, onOpenChange }: { app: string; user: User; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const form = useForm({
    resolver: zodResolver(z.object({ password, confirm: z.string() }).refine((v) => v.password === v.confirm, { path: ["confirm"], error: () => t("users.mismatch") })),
    defaultValues: { password: "", confirm: "" },
  });
  return (
    <FormDialog
      form={form}
      open={open}
      onOpenChange={(next) => {
        form.reset();
        onOpenChange(next);
      }}
      title={t("users.setPassword")}
      description={t(user.userId === me.userId ? "users.setOwnPasswordHint" : "users.setPasswordHint", { name: nameOf(user) })}
      onSubmit={(v) => api.post(appPath(app, `/users/${enc(user.userId)}:setPassword`), { password: v.password })}
    >
      <FormField control={form.control} name="password" label={t("users.newPassword")} description={t("forms.password")}>
        {(field) => <Input {...field} type="password" autoComplete="new-password" />}
      </FormField>
      <FormField control={form.control} name="confirm" label={t("users.confirmPassword")}>
        {(field) => <Input {...field} type="password" autoComplete="new-password" />}
      </FormField>
    </FormDialog>
  );
}
