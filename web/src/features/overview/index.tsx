import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AppWindow, ArrowRight, CircleCheck, Globe, Network, TriangleAlert, Users } from "lucide-react";
import { useTranslation } from "react-i18next";

import { AppMark } from "@/components/app-mark";
import { ErrorAlert } from "@/components/error-alert";
import { Copyable, Facts } from "@/components/facts";
import { PageHeader } from "@/components/page-header";
import { Figure, Figures, Section } from "@/components/section";
import { Button } from "@/components/ui/button";
import { useSession } from "@/context/session";
import type { App } from "@/lib/api";
import { nameOf } from "@/lib/api";
import { hints } from "@/lib/attention";
import { appsQuery } from "@/lib/queries";

// Overview is ward at a glance: its apps, what is worth a look in their
// settings, and what a client needs to know of this ward.
export function Overview() {
  const { t } = useTranslation();
  const { me, config } = useSession();
  const list = useQuery(appsQuery);
  const apps = list.data ?? [];
  const pools = new Set(apps.map((a) => a.poolId)).size;
  const providers = apps.flatMap((a) => a.identityProviders).length;
  const look = apps.flatMap((app) => hints(app).map((hint) => ({ app, hint })));
  const issuer = config.issuer.replace(/\/+$/, "");
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={t("overview.hello", { name: nameOf(me) })} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Figures className="mb-6">
        <Figure icon={AppWindow} label={t("nav.pages.apps")} value={apps.length} loading={list.isPending} />
        <Figure icon={Users} label={t("overview.pools")} value={pools} sub={t("overview.poolsHint")} loading={list.isPending} />
        <Figure icon={Globe} label={t("overview.loginPage")} value={apps.filter((a) => a.redirectUris.length > 0).length} sub={t("overview.loginPageHint")} loading={list.isPending} />
        <Figure icon={Network} label={t("nav.pages.providers")} value={providers} sub={t("overview.providersHint")} loading={list.isPending} />
      </Figures>
      <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
        <Section className="lg:col-span-7" title={t("nav.pages.apps")} action={<Button variant="ghost" size="sm" nativeButton={false} render={<Link to="/apps" />}>{t("overview.allApps")}<ArrowRight /></Button>}>
          <ul className="flex flex-col gap-2">
            {apps.slice(0, 6).map((a) => (
              <AppRow key={a.appId} app={a} />
            ))}
          </ul>
        </Section>
        <div className="flex min-w-0 flex-col gap-6 lg:col-span-5">
          <Section title={t("overview.look")}>
            {look.length === 0 ? (
              <p className="flex items-center gap-2 text-sm text-muted-foreground">
                <CircleCheck className="size-4 text-success" aria-hidden="true" />
                {t("overview.lookNone")}
              </p>
            ) : (
              <ul className="flex flex-col gap-3">
                {look.map(({ app, hint }) => (
                  <li key={app.appId + hint} className="flex items-start gap-3 text-sm">
                    <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
                    <span>
                      <Link to="/apps/$app/sign-in" params={{ app: app.appId }} className="text-link font-medium">
                        {app.name}
                      </Link>
                      <span className="block text-muted-foreground">{t(`overview.hints.${hint}`)}</span>
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </Section>
          <Section title={t("overview.connect")} description={t("overview.connectHint")}>
            <Facts
              items={[
                [t("overview.issuer"), <Copyable key="issuer" value={issuer} />],
                [t("overview.discovery"), <Copyable key="discovery" value={`${issuer}/.well-known/openid-configuration`} />],
                [t("providers.callback"), <Copyable key="callback" value={`${issuer}/oauth2/callback`} />],
              ]}
            />
          </Section>
        </div>
      </div>
    </>
  );
}

function AppRow({ app }: { app: App }) {
  const { t } = useTranslation();
  return (
    <li>
      <Link to="/apps/$app/users" params={{ app: app.appId }} className="group flex items-center gap-3 rounded-xl border p-3 outline-ring transition-colors hover:border-input hover:bg-muted/50 focus-visible:outline-2">
        <AppMark app={app} />
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate font-medium">{app.name}</span>
          <span className="truncate text-xs text-muted-foreground">{t("overview.signInBy", { methods: app.signIn.map((m) => t(`signIn.methods.${m as "password"}`)).join(" · ") })}</span>
        </span>
        <ArrowRight className="size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5" aria-hidden="true" />
      </Link>
    </li>
  );
}
