import { AppMark } from "@luminyra/console/app-mark";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { FlowGraph, type FlowLink, type FlowNode } from "@luminyra/console/flow-graph";
import { color } from "@luminyra/console/lib/chart-colors";
import { moreLink } from "@luminyra/console/overview";
import { Button } from "@luminyra/console/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { Link } from "@tanstack/react-router";
import { Plus, TriangleAlert, UserPlus } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";

import { useWayName, WayIcon, Ways } from "@/components/icons";
import type { App } from "@/lib/api";
import { hints } from "@/lib/attention";
import { useAppMark } from "@/lib/queries";
import { type Pool, poolsOf, type Way } from "@/lib/sign-in-flow";

import { MethodsEdit } from "./methods-edit";

// So many apps are found at a glance; with more there is a search.
const few = 8;

// SignInFlow draws how people get in: from the apps, through the ways each has
// on, to the users it signs in. Apps that share their users end in one place,
// and a way stands once for the users it is for, so that what lights up is
// what is really joined.
export function SignInFlow({ apps }: { apps: App[] }) {
  const { t } = useTranslation();
  const wayName = useWayName();
  const mark = useAppMark();
  const pools = useMemo(() => poolsOf(apps), [apps]);
  const { nodes, links } = useMemo(() => {
    const nodes: FlowNode[] = [];
    const links: FlowLink[] = [];
    for (const p of pools) {
      const ink = color(p.slot);
      for (const a of p.apps) {
        const [hint] = hints(a);
        nodes.push({ id: `a:${a.appId}`, column: 0, group: `a:${p.id}`, label: a.name, sub: t(a.signUp.length > 0 ? "overview.signUpOpen" : "overview.signUpClosed"), icon: <AppMark {...mark(a)} size="sm" beside />, tone: hint ? "warn" : "ok", state: hint && t(`overview.hintsShort.${hint}`) });
      }
      for (const { way, apps: by } of p.ways) {
        const id = `w:${p.id} ${way.id}`;
        nodes.push({ id, column: 1, group: `w:${p.id}`, label: wayName(way), sub: by.length > 1 ? t("ways.usedBy", { count: by.length }) : undefined, icon: <WayIcon way={way} color={ink} />, keywords: by.map((a) => a.name).join(" ") });
        for (const a of by) links.push({ from: `a:${a.appId}`, to: id, value: 1, color: ink });
        links.push({ from: id, to: `p:${p.id}`, value: by.length, color: ink });
      }
      nodes.push({ id: `p:${p.id}`, column: 2, label: t("ways.pool", { name: p.name }), sub: p.apps.length > 1 ? t("ways.shared", { count: p.apps.length }) : t("ways.own"), icon: <EntityIcon kind="segment" color={ink} />, keywords: p.apps.map((a) => a.name).join(" ") });
    }
    return { nodes, links };
  }, [pools, t, wayName, mark]);
  const groups = Object.fromEntries(
    pools.flatMap((p) => [
      [`a:${p.id}`, { label: t("ways.appsOf", { name: p.name }), sub: t("ways.apps", { count: p.apps.length }), icon: <EntityIcon kind="application" color={color(p.slot)} /> }],
      [`w:${p.id}`, { label: t("ways.waysOf", { name: p.name }), sub: t("ways.ways", { count: p.ways.length }), icon: <EntityIcon kind="credential" color={color(p.slot)} /> }],
    ]),
  );
  const byApp = new Map(apps.map((a) => [`a:${a.appId}`, a]));
  return (
    <FlowGraph
      label={t("ways.summary", { count: apps.length })}
      columns={[{ title: t("ways.columns.app"), share: 1.25 }, { title: t("ways.columns.way") }, { title: t("ways.columns.users"), share: 1.25 }]}
      nodes={nodes}
      links={links}
      groups={groups}
      toolbar={apps.length > few}
      search={t("ways.search")}
      filters={[
        { id: "open", label: t("overview.figures.open"), icon: <UserPlus />, test: (n) => (byApp.get(n.id)?.signUp.length ?? 0) > 0 },
        { id: "hint", label: t("ways.withHint"), icon: <TriangleAlert />, test: (n) => n.tone === "warn" },
      ]}
      detail={(n, close) => {
        const app = byApp.get(n.id);
        if (app) return <AppDetail app={app} pool={pools.find((p) => p.id === app.poolId)!} onDone={close} />;
        const pool = pools.find((p) => n.id === `p:${p.id}`);
        if (pool) return <PoolDetail pool={pool} />;
        for (const p of pools) for (const w of p.ways) if (n.id === `w:${p.id} ${w.way.id}`) return <WayDetail way={w.way} apps={w.apps} />;
        return null;
      }}
      table={(kept) => <AppsTable apps={apps.filter((a) => kept.has(`a:${a.appId}`))} pools={pools} />}
      legend={<span>{t("ways.legend")}</span>}
    />
  );
}

export function NoApps() {
  const { t } = useTranslation();
  return (
    <FlowEmpty
      columns={[{ title: t("ways.columns.app"), kind: "application" }, { title: t("ways.columns.way"), kind: "credential" }, { title: t("ways.columns.users"), kind: "segment" }]}
      action={
        <Button nativeButton={false} render={<Link to="/apps" search={{ create: 1 }} />}>
          <Plus />
          {t("apps.create")}
        </Button>
      }
    >
      {t("ways.empty")}
    </FlowEmpty>
  );
}

const others = (pool: Pool, app: App) => pool.apps.filter((a) => a.appId !== app.appId);

function AppDetail({ app, pool, onDone }: { app: App; pool: Pool; onDone: () => void }) {
  const { t } = useTranslation();
  const shares = others(pool, app);
  return (
    <>
      {hints(app).map((h) => (
        <p key={h} className="flex gap-2 text-sm text-pretty">
          <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
          {t(`overview.hints.${h}`)}
        </p>
      ))}
      {shares.length > 0 && <p className="text-sm text-pretty text-muted-foreground">{t("ways.sharesWith", { names: shares.map((a) => a.name).join(t("common.listComma")) })}</p>}
      <MethodsEdit app={app} onDone={onDone} />
      <div className="flex flex-wrap gap-x-4 gap-y-1 border-t pt-3">
        <Link to="/apps/$app/sign-in" params={{ app: app.appId }} className={moreLink}>
          {t("ways.allSettings")}
        </Link>
        <Link to="/apps/$app/providers" params={{ app: app.appId }} className={moreLink}>
          {t("nav.pages.providers")}
        </Link>
        <Link to="/apps/$app/users" params={{ app: app.appId }} className={moreLink}>
          {t("nav.pages.users")}
        </Link>
      </div>
    </>
  );
}

function WayDetail({ way, apps }: { way: Way; apps: App[] }) {
  const { t } = useTranslation();
  const mark = useAppMark();
  return (
    <>
      {way.provider?.issuer && <p className="text-xs break-all text-muted-foreground">{way.provider.issuer}</p>}
      <p className="text-sm text-muted-foreground">{t("ways.onIn")}</p>
      <ul className="flex flex-col gap-1.5 text-sm">
        {apps.map((a) => (
          <li key={a.appId} className="flex items-center gap-2">
            <AppMark {...mark(a)} size="xs" beside />
            <Link to={way.kind === "provider" ? "/apps/$app/providers" : "/apps/$app/sign-in"} params={{ app: a.appId }} className="text-link min-w-0 truncate font-medium">
              {a.name}
            </Link>
          </li>
        ))}
      </ul>
    </>
  );
}

function PoolDetail({ pool }: { pool: Pool }) {
  const { t } = useTranslation();
  const mark = useAppMark();
  return (
    <>
      <p className="text-sm text-pretty text-muted-foreground">{t(pool.apps.length > 1 ? "ways.sharedHint" : "ways.ownHint")}</p>
      <ul className="flex flex-col gap-1.5 text-sm">
        {pool.apps.map((a) => (
          <li key={a.appId} className="flex items-center gap-2">
            <AppMark {...mark(a)} size="xs" beside />
            <span className="min-w-0 truncate">{a.name}</span>
          </li>
        ))}
      </ul>
      <Link to="/apps/$app/users" params={{ app: pool.apps[0].appId }} className={moreLink}>
        {t("ways.seeUsers")}
      </Link>
    </>
  );
}

// AppsTable is the same as rows, which a phone shows.
function AppsTable({ apps, pools }: { apps: App[]; pools: Pool[] }) {
  const { t } = useTranslation();
  const mark = useAppMark();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("ways.columns.app")}</TableHead>
          <TableHead>{t("ways.columns.way")}</TableHead>
          <TableHead className="max-sm:hidden">{t("ways.columns.users")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {pools.flatMap((p) => p.apps.filter((a) => apps.includes(a)).map((a) => (
          <TableRow key={a.appId}>
            <TableCell className="w-1/2 max-w-0 whitespace-normal">
              <span className="flex min-w-0 items-center gap-3">
                <AppMark {...mark(a)} size="sm" beside />
                <span className="flex min-w-0 flex-col">
                  <Link to="/apps/$app/sign-in" params={{ app: a.appId }} className="text-link font-medium break-words">
                    {a.name}
                  </Link>
                  <span className="text-xs text-muted-foreground">{t(a.signUp.length > 0 ? "overview.signUpOpen" : "overview.signUpClosed")}</span>
                  {hints(a).slice(0, 1).map((h) => (
                    <span key={h} className="mt-0.5 inline-flex items-center gap-1 text-xs text-warning">
                      <TriangleAlert className="size-3.5 shrink-0" aria-hidden="true" />
                      {t(`overview.hintsShort.${h}`)}
                    </span>
                  ))}
                  {p.apps.length > 1 && <span className="text-xs text-muted-foreground sm:hidden">{t("ways.sharesWith", { names: others(p, a).map((o) => o.name).join(t("common.listComma")) })}</span>}
                </span>
              </span>
            </TableCell>
            <TableCell className="whitespace-normal">
              <Ways app={a} />
            </TableCell>
            <TableCell className="max-sm:hidden">
              <span className="flex items-center gap-2">
                <EntityIcon kind="segment" color={color(p.slot)} />
                {t("ways.pool", { name: p.name })}
              </span>
            </TableCell>
          </TableRow>
        )))}
      </TableBody>
    </Table>
  );
}
