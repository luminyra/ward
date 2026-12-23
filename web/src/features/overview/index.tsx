import { StatusPill } from "@luminyra/console/cells";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable } from "@luminyra/console/facts";
import { relative } from "@luminyra/console/lib/format";
import { Count, Counts, moreLink, overviewColumns, Picture, Todo, Todos } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { List, ListItem, Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { When } from "@luminyra/console/when";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { KeyRound, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { AppMark } from "@/components/app-mark";
import { useSession } from "@/context/session";
import { useEventName } from "@/hooks/use-event-name";
import { api, type App, type Machine } from "@/lib/api";
import { hints } from "@/lib/attention";
import { expiring } from "@/lib/expiry";
import { appsQuery, machinesQuery, myEventsQuery } from "@/lib/queries";
import { eventTone } from "@/lib/tone";

// How many apps the overview shows; the rest are in the list.
const shown = 8;

// Overview is ward at a glance: its figures in a line, what needs doing, its
// apps, and beside them what a client needs to know of ward.
export function Overview() {
  const { t } = useTranslation();
  const list = useQuery(appsQuery);
  const apps = list.data ?? [];
  // The first page of each app's machines; + says that there are more.
  const machines = useQueries({ queries: apps.map((a) => firstMachines(a.appId)) });
  const known = machines.flatMap((q) => q.data?.items ?? []);
  const more = machines.some((q) => q.data?.next || q.isError);
  const waiting = list.isPending || machines.some((q) => q.isPending);
  const keys = apps.flatMap((app, i) => expiring(machines[i]?.data?.items ?? []).map((k) => ({ app, ...k })));
  const settings = apps.flatMap((app) => hints(app).map((hint) => ({ app, hint })));
  const open = apps.filter((a) => a.signUp.length > 0).length;
  const off = known.filter((m) => m.disabled).length;
  const count = (n: number) => `${n}${more ? "+" : ""}`;
  return (
    <>
      <PageHeader
        title={t("nav.pages.overview")}
        description={
          <Counts>
            {list.isSuccess && <Count label={t("overview.figures.apps")}>{apps.length}</Count>}
            {list.isSuccess && <Count label={t("overview.figures.open")}>{open}</Count>}
            {!waiting && <Count label={t("overview.figures.machines")} note={off > 0 && t("overview.figures.machinesOff", { count: off })}>{count(known.length)}</Count>}
            {!waiting && <Count label={t("overview.figures.expiring")}>{count(keys.length)}</Count>}
          </Counts>
        }
        actions={<Button nativeButton={false} render={<Link to="/apps" search={{ create: 1 }} />}><Plus />{t("apps.create")}</Button>}
      />
      <ErrorAlert error={list.error} className="mb-5" />
      <div className={overviewColumns}>
        {!list.error && (
          <div>
            <Todos title={t("overview.todo")} count={keys.length + settings.length} done={t("overview.todoNone")} loading={waiting}>
              {keys.map(({ app, machine, key, expired }) => (
                <Todo key={key.keyId} icon={<KeyRound />} tone={expired ? "bad" : "warn"} title={app.name} action={<Link to="/apps/$app/machines/$machine" params={{ app: app.appId, machine: machine.machineId }} className={moreLink}>{t("overview.fix.key")}</Link>}>
                  {t(expired ? "overview.keyExpired" : "overview.keyExpires", { key: key.name || key.keyId, machine: machine.displayName, when: relative(key.expireTime) })}
                </Todo>
              ))}
              {settings.map(({ app, hint }) => (
                <Todo key={app.appId + hint} title={app.name} action={<Link to="/apps/$app/sign-in" params={{ app: app.appId }} className={moreLink}>{t("overview.fix.settings")}</Link>}>
                  {t(`overview.hints.${hint}`)}
                </Todo>
              ))}
            </Todos>
            <Section flush title={t("nav.pages.apps")} action={apps.length > shown && <Link to="/apps" className={moreLink}>{t("overview.allApps", { count: apps.length })}</Link>}>
              <List loading={list.isPending} empty={apps.length === 0 && t("apps.none")}>{apps.slice(0, shown).map((a) => <AppRow key={a.appId} app={a} />)}</List>
            </Section>
          </div>
        )}
        <div>
          <Connect />
          <Recent />
        </div>
      </div>
    </>
  );
}

const firstMachines = (app: string) => ({
  queryKey: [...machinesQuery(app).queryKey, "first"],
  queryFn: () => api.get<{ machines: Machine[]; nextPageToken?: string }>("/v1/machines", { pageSize: 100 }, app).then((r) => ({ items: r.machines ?? [], next: r.nextPageToken ?? "" })),
});

// AppRow is an app and how its users get in.
function AppRow({ app }: { app: App }) {
  const { t } = useTranslation();
  const ways = [...app.signIn.map((m) => t(`signIn.methods.${m as "password"}`)), ...(app.passkeyRpId ? [t("signIn.passkeys")] : []), ...app.identityProviders.map((p) => p.name)].join(t("common.listComma"));
  return (
    <ListItem className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-6 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)_8.5rem]">
      <span className="flex min-w-0 items-center gap-3">
        <AppMark app={app} size="sm" className="mx-0.5" />
        <Link to="/apps/$app/users" params={{ app: app.appId }} title={app.name} className="text-link truncate font-medium">{app.name}</Link>
      </span>
      <span className="truncate text-muted-foreground max-sm:hidden" title={ways}>{ways}</span>
      <span className="text-right whitespace-nowrap text-muted-foreground">{t(app.signUp.length > 0 ? "overview.signUpOpen" : "overview.signUpClosed")}</span>
    </ListItem>
  );
}

// Connect is what a client is set up with: ward's addresses.
function Connect() {
  const { t } = useTranslation();
  const { config } = useSession();
  const issuer = config.issuer.replace(/\/+$/, "");
  const addresses = [
    [t("overview.issuer"), issuer],
    [t("overview.discovery"), `${issuer}/.well-known/openid-configuration`],
    [t("providers.callback"), `${issuer}/oauth2/callback`],
  ];
  return (
    <Section title={t("overview.connect")}>
      <div className="flex items-center gap-4">
        <Picture />
        <p className="text-xs text-pretty text-muted-foreground">{t("overview.connectHint")}</p>
      </div>
      <dl className="flex flex-col gap-2.5">
        {addresses.map(([label, value]) => (
          <div key={label} className="min-w-0">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="[&>span]:flex [&>span]:justify-between"><Copyable value={value} /></dd>
          </div>
        ))}
      </dl>
    </Section>
  );
}

// Recent is how the account signed in was signed in to of late, so that a
// sign-in of someone else's stands out.
function Recent() {
  const { t } = useTranslation();
  const name = useEventName();
  const events = useQuery(myEventsQuery);
  const signIns = (events.data ?? []).filter((e) => /^(signed_in|sign_in_failed|sign_in_rejected|password_rejected|factor_rejected)$/.test(e.type)).slice(0, 4);
  return (
    <Section flush title={t("overview.recent")} action={<Link to="/me" className={moreLink}>{t("overview.recentAll")}</Link>}>
      <ErrorAlert error={events.error} className="m-4 w-auto" />
      {!events.error && (
        <List loading={events.isPending} empty={events.isSuccess && signIns.length === 0 && t("overview.noRecent")}>
          {signIns.map((e) => (
            <ListItem key={e.time} className="min-h-15">
              <span className="flex min-w-0 flex-col leading-snug">
                <span>{eventTone(e.type) === "bad" ? <StatusPill tone="bad">{name(e.type)}</StatusPill> : name(e.type)}</span>
                <span className="truncate text-xs text-muted-foreground tabular-nums">{e.ipAddress}</span>
              </span>
              <When value={e.time} ago />
            </ListItem>
          ))}
        </List>
      )}
    </Section>
  );
}
