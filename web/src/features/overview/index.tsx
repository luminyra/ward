import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable } from "@luminyra/console/facts";
import { relative } from "@luminyra/console/lib/format";
import { moreLink, overviewColumns, Picture, Todo, Todos } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { Figure, Figures, List, ListItem, Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AppWindow, Bot, KeyRound, Plus, UserPlus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { EventMark } from "@/components/icons";
import { useSession } from "@/context/session";
import { useEventName } from "@/hooks/use-event-name";
import { api, type Machine } from "@/lib/api";
import { hints } from "@/lib/attention";
import { expiring } from "@/lib/expiry";
import { appsQuery, machinesQuery, myEventsQuery } from "@/lib/queries";
import { isSignIn } from "@/lib/sign-ins";
import { poolsOf } from "@/lib/sign-in-flow";
import { eventTone } from "@/lib/tone";

import { NoApps, SignInFlow } from "./flow";

// Overview is ward at a glance: its figures, what needs doing, how people get
// in to the apps, and beside them what a client needs to know of ward.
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
  const unread = !list.data || (apps.length > 0 && machines.every((q) => q.isError));
  const count = (n: number) => `${n}${more ? "+" : ""}`;
  const pools = poolsOf(apps).length;
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} actions={<Button nativeButton={false} render={<Link to="/apps" search={{ create: 1 }} />}><Plus />{t("apps.create")}</Button>} />
      <Figures className="mb-5">
        <Figure icon={AppWindow} label={t("overview.figures.apps")} loading={list.isPending} value={list.data ? apps.length : "—"} sub={list.data && apps.length > 0 && t("overview.figures.pools", { count: pools })} />
        <Figure icon={UserPlus} label={t("overview.figures.open")} loading={list.isPending} value={list.data ? open : "—"} sub={list.data && apps.length > open && t("overview.figures.closed", { count: apps.length - open })} />
        <Figure icon={Bot} label={t("overview.figures.machines")} loading={waiting} value={unread ? "—" : count(known.length)} sub={list.data && off > 0 && t("overview.figures.machinesOff", { count: off })} />
        <Figure icon={KeyRound} label={t("overview.figures.expiring")} loading={waiting} value={unread ? "—" : count(keys.length)} tone={keys.length ? "alert" : undefined} sub={keys.length > 0 && t("overview.figures.next", { when: relative(keys.map((k) => k.key.expireTime ?? "").sort()[0]) })} />
      </Figures>
      <ErrorAlert error={list.error} className="mb-5" />
      <div className={overviewColumns}>
        {!list.error && (
          <div>
            <Todos title={t("overview.todo")} count={keys.length + settings.length} done={t("overview.todoNone")} loading={waiting} error={machines.find((q) => q.isError)?.error}>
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
            <Section flush title={t("ways.title")} description={t("ways.description")} action={apps.length > 0 && <Link to="/apps" className={moreLink}>{t("overview.allApps", { count: apps.length })}</Link>}>
              {list.isPending ? <Skeleton className="m-5 h-72 rounded-lg" /> : apps.length ? <SignInFlow apps={apps} /> : <NoApps />}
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
  const signIns = (events.data ?? []).filter((e) => isSignIn(e.type)).slice(0, 4);
  return (
    <Section flush title={t("overview.recent")} action={<Link to="/me" className={moreLink}>{t("overview.recentAll")}</Link>}>
      <ErrorAlert error={events.error} className="m-4 w-auto" />
      {!events.error && (
        <List loading={events.isPending} empty={events.isSuccess && signIns.length === 0 && t("overview.noRecent")}>
          {signIns.map((e) => (
            <ListItem key={e.time} className="min-h-15">
              <span className="flex min-w-0 items-center gap-3">
                <EventMark type={e.type} />
                <span className="flex min-w-0 flex-col leading-snug">
                  <span className={eventTone(e.type) === "bad" ? "font-medium text-destructive" : undefined}>{name(e.type)}</span>
                  <span className="truncate text-xs text-muted-foreground tabular-nums">{e.ipAddress}</span>
                </span>
              </span>
              <When value={e.time} ago />
            </ListItem>
          ))}
        </List>
      )}
    </Section>
  );
}
