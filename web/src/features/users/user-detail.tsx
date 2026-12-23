import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { FormSection } from "@luminyra/console/form-section";
import { time } from "@luminyra/console/lib/format";
import { RowMenu } from "@luminyra/console/row-menu";
import { List, ListItem, Section, Settings } from "@luminyra/console/section";
import { TagInput } from "@luminyra/console/tag-input";
import { Tags } from "@luminyra/console/tags";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Ban, LockKeyhole, Power, ShieldOff, Trash2 } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Events } from "@/components/events";
import { WayIcon } from "@/components/icons";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@/components/detail-header";
import { useSession } from "@/context/session";
import { Known, UserState } from "@/features/users";
import { type Access, api, appPath, enc, type Identity, nameOf, type User } from "@/lib/api";
import { joinList, splitList } from "@/lib/lines";
import { useApp, usePages, userEventsQuery, userQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { password } from "@/lib/schemas";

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
  if (u.isError) return <DetailError name={user} error={u.error} />;
  if (!u.data) return <DetailHeaderSkeleton />;
  const who = u.data;
  const name = nameOf(who);
  const self = user === me.userId;
  const facts: [string, ReactNode][] = [
    [t("users.displayName"), who.displayName],
    [t("users.email"), who.email && <Known value={who.email} verified={who.emailVerified} />],
    [t("users.username"), who.username],
    [t("users.phone"), who.phone && <Known value={who.phone} verified={who.phoneVerified} />],
    ["ID", <Copyable key="id" value={who.userId} />],
    [t("common.created"), time(who.createTime)],
  ];
  return (
    <>
      <DetailHeader
        name={name}
        label={t("users.profile")}
        facts={facts}
        status={<><UserState disabled={who.disabled} />{self && t("users.you")}</>}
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
      <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1fr)_22rem]">
        <Events list={events} description={t("events.userHint")} />
        <div className="flex min-w-0 flex-col gap-5">
          {access.error ? <ErrorAlert error={access.error} /> : !access.data ? <Skeleton className="h-48 rounded-xl" /> : (
            <Settings>
              <Roles app={app} name={settings?.name ?? ""} user={user} roles={access.data.roles} console={app === config.client_id} />
            </Settings>
          )}
          {!access.error && (
            <Section flush title={t("nav.pages.organizations")} description={t("users.organizationsHint")}>
              <List loading={access.isPending} empty={access.data?.organizations.length === 0 && t("users.noOrganizations")}>
                {access.data?.organizations.map(({ organization: o, roles }) => (
                  <ListItem key={o.organizationId} className="flex-col items-start justify-center gap-1.5 py-2.5">
                    <Link to="/apps/$app/organizations/$organization" params={{ app, organization: o.organizationId }} className="text-link font-medium">
                      {o.name}
                    </Link>
                    <Tags items={roles} />
                  </ListItem>
                ))}
              </List>
            </Section>
          )}
          <Identities app={app} user={user} />
        </div>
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
      <FormField control={form.control} name="roles" description={isConsole ? t("users.consoleRoles") : t("users.rolesFormat")}>
        {(field) => <TagInput {...field} aria-label={t("users.roles")} mono placeholder="editor" suggestions={isConsole ? [{ value: "ward.admin" }] : []} />}
      </FormField>
    </FormSection>
  );
}

function Identities({ app, user }: { app: string; user: string }) {
  const { t } = useTranslation();
  const list = useQuery({ queryKey: qk.identities(app, user), queryFn: () => api.get<{ identities: Identity[] }>(appPath(app, `/users/${enc(user)}/identities`)).then((r) => r.identities ?? []) });
  return (
    <Section flush title={t("users.identities")} description={t("users.identitiesHint")}>
      <ErrorAlert error={list.error} className="m-4 w-auto" />
      {!list.error && (
        <List loading={list.isPending} empty={list.data?.length === 0 && t("users.noIdentities")}>
          {list.data?.map((i) => (
            <ListItem key={i.identityId}>
              <span className="flex min-w-0 items-center gap-3">
                <WayIcon way={{ kind: "provider", name: i.provider }} />
                <span className="flex min-w-0 flex-col leading-snug">
                  <span className="font-medium">{i.provider}</span>
                  <span className="text-xs break-all text-muted-foreground">{i.email || i.subject}</span>
                </span>
              </span>
              <When value={i.createTime} ago />
            </ListItem>
          ))}
        </List>
      )}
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
