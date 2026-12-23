import { DocumentTitle } from "@luminyra/console/console";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable } from "@luminyra/console/facts";
import { initials } from "@luminyra/console/lib/avatar";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ChevronRight, CircleCheck, Plus, TriangleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import type { App } from "@/lib/api";
import { nameOf } from "@/lib/api";
import { hints } from "@/lib/attention";
import { appsQuery, useAppTint } from "@/lib/queries";

// How many apps the overview shows; the rest are in the list.
const shown = 8;

// Overview is ward at a glance: a ticket of ward's own, with what a client
// needs to know of it, what is worth a look, and a ticket for every app.
export function Overview() {
  const { t } = useTranslation();
  const { me, config } = useSession();
  const list = useQuery(appsQuery);
  const apps = list.data ?? [];
  const look = apps.flatMap((app) => hints(app).map((hint) => ({ app, hint })));
  const issuer = config.issuer.replace(/\/+$/, "");
  const addresses = [
    [t("overview.issuer"), issuer],
    [t("overview.discovery"), `${issuer}/.well-known/openid-configuration`],
    [t("providers.callback"), `${issuer}/oauth2/callback`],
  ];
  return (
    <>
      <DocumentTitle>{t("nav.pages.overview")}</DocumentTitle>
      <section className="ticket mb-6 grid overflow-hidden rounded-3xl bg-ticket [--notch:12px] [--stub:calc(100%-26rem)] max-lg:mask-none lg:grid-cols-[1fr_26rem]">
        <div className="flex min-w-0 flex-col p-6 sm:p-10">
          <h1 className="text-title">{t("nav.pages.overview")}</h1>
          <p className="mt-1 text-muted-foreground">{t("overview.hello", { name: nameOf(me) })}</p>
          <h2 className="mt-8 text-sm font-semibold">{t("overview.connect")}</h2>
          <p className="mt-0.5 text-sm text-muted-foreground">{t("overview.connectHint")}</p>
          <dl className="mt-3 grid gap-x-6 text-sm sm:grid-cols-[auto_minmax(0,1fr)]">
            {addresses.map(([label, value]) => (
              <div key={label} className="col-span-full grid grid-cols-subgrid items-center border-t border-ticket-line py-1.5 max-sm:grid-cols-1">
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="min-w-0"><Copyable value={value} /></dd>
              </div>
            ))}
          </dl>
        </div>
        <div className="drawing hidden items-center border-l-2 border-dashed border-background lg:grid">
          <img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" width={640} height={480} className="w-full" />
        </div>
      </section>
      <ErrorAlert error={list.error} className="mb-4" />
      {list.isSuccess && (
        <section aria-label={t("overview.look")} className="mb-10 flex flex-col gap-x-8 gap-y-3 px-1 text-sm sm:flex-row">
          <h2 className="shrink-0 font-semibold">{t("overview.look")}</h2>
          {look.length === 0 ? (
            <p className="flex items-center gap-2 text-muted-foreground">
              <CircleCheck className="size-4 text-success" aria-hidden="true" />
              {t("overview.lookNone")}
            </p>
          ) : (
            <ul className="flex flex-col gap-2">
              {look.map(({ app, hint }) => (
                <li key={app.appId + hint} className="flex items-start gap-2">
                  <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
                  <span className="text-muted-foreground">
                    <Link to="/apps/$app/sign-in" params={{ app: app.appId }} className="text-link mr-2 font-medium text-foreground">
                      {app.name}
                    </Link>
                    {t(`overview.hints.${hint}`)}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
      <div className="mb-4 flex items-baseline justify-between gap-4 px-1">
        <h2 className="text-xl font-semibold">{t("nav.pages.apps")}</h2>
        {apps.length > shown && (
          <Link to="/apps" className="text-link text-sm font-medium">
            {t("overview.allApps", { count: apps.length })}
          </Link>
        )}
      </div>
      <ul className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
        {list.isPending && Array.from({ length: 3 }, (_, i) => <Skeleton key={i} className="h-32 rounded-2xl" />)}
        {apps.slice(0, shown).map((a) => (
          <Pass key={a.appId} app={a} />
        ))}
        {list.isSuccess && (
          <li className={cn(apps.length % 3 === 0 && "xl:col-span-3", apps.length % 2 === 0 && "sm:max-xl:col-span-2")}>
            <Link to="/apps" search={{ create: 1 }} className="flex h-full min-h-14 items-center justify-center gap-2 rounded-2xl border-2 border-dashed border-ticket-line text-sm font-medium text-muted-foreground outline-ring transition-colors hover:border-primary hover:text-brand-ink focus-visible:outline-2">
              <Plus className="size-4" aria-hidden="true" />
              {t("apps.create")}
            </Link>
          </li>
        )}
      </ul>
    </>
  );
}

// Pass is an app's ticket: its letters on the stub, how its users get in
// beside it.
function Pass({ app }: { app: App }) {
  const { t } = useTranslation();
  const tint = useAppTint(app.appId);
  const ways = [...app.signIn.map((m) => t(`signIn.methods.${m as "password"}`)), ...(app.passkeyRpId ? [t("signIn.passkeys")] : []), ...app.identityProviders.map((p) => p.name)];
  return (
    <li className="min-w-0">
      <Link to="/apps/$app/users" params={{ app: app.appId }} className="ticket group grid h-full min-h-32 grid-cols-[var(--stub)_1fr] overflow-hidden rounded-2xl bg-ticket ring-ring outline-none ring-inset [--notch:8px] [--stub:5.5rem] focus-visible:ring-3">
        <span className={cn("grid place-items-center border-r-2 border-dashed border-background text-3xl font-semibold", tint)} aria-hidden="true">
          {initials(app.name)}
        </span>
        <span className="flex min-w-0 items-center gap-3 px-5 py-4">
          <span className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="line-clamp-2 text-section">{app.name}</span>
            <span className="truncate text-sm text-muted-foreground">{ways.join(t("common.listComma"))}</span>
            <span className="text-sm text-muted-foreground">{t(app.signUp.length > 0 ? "overview.signUpOpen" : "overview.signUpClosed")}</span>
          </span>
          <ChevronRight className="size-5 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5" aria-hidden="true" />
        </span>
      </Link>
    </li>
  );
}
