import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { CircleCheck, Plus, TriangleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ErrorAlert } from "@/components/error-alert";
import { Copyable, Facts } from "@/components/facts";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { Skeleton } from "@/components/ui/skeleton";
import { useSession } from "@/context/session";
import type { App } from "@/lib/api";
import { nameOf } from "@/lib/api";
import { hints } from "@/lib/attention";
import { initials, inkOf } from "@/lib/avatar";
import { appsQuery } from "@/lib/queries";

// How many apps the overview shows; the rest are in the list.
const shown = 8;

// Overview is ward at a glance: its apps, what is worth a look in their
// settings, and what a client needs to know of this ward.
export function Overview() {
  const { t } = useTranslation();
  const { me, config } = useSession();
  const list = useQuery(appsQuery);
  const apps = list.data ?? [];
  const look = apps.flatMap((app) => hints(app).map((hint) => ({ app, hint })));
  const issuer = config.issuer.replace(/\/+$/, "");
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={t("overview.hello", { name: nameOf(me) })} />
      <ErrorAlert error={list.error} className="mb-4" />
      <ul className="mb-8 grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
        {list.isPending && Array.from({ length: 3 }, (_, i) => <Skeleton key={i} className="h-28 rounded-2xl" />)}
        {apps.slice(0, shown).map((a) => (
          <Pass key={a.appId} app={a} />
        ))}
        {list.isSuccess && (
          <li>
            <Link to="/apps" search={{ create: 1 }} className="flex h-full min-h-28 items-center justify-center gap-2 rounded-2xl border border-dashed border-input text-sm font-medium text-muted-foreground outline-ring transition-colors hover:border-primary hover:text-brand-ink focus-visible:outline-2">
              <Plus className="size-4" aria-hidden="true" />
              {t("apps.create")}
            </Link>
          </li>
        )}
      </ul>
      {apps.length > shown && (
        <Link to="/apps" className="text-link -mt-4 mb-8 inline-block text-sm font-medium">
          {t("overview.allApps", { count: apps.length })}
        </Link>
      )}
      <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-2">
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
    </>
  );
}

// Pass is an app: its letters on the stub, how its users get in beside it.
function Pass({ app }: { app: App }) {
  const { t } = useTranslation();
  const ways = [...app.signIn.map((m) => t(`signIn.methods.${m as "password"}`)), ...(app.passkeyRpId ? [t("signIn.passkeys")] : []), ...app.identityProviders.map((p) => p.name)];
  return (
    <li className="min-w-0">
      <Link to="/apps/$app/users" params={{ app: app.appId }} className="pass [--notch:7px] [--stub:5rem] group grid h-full min-h-28 grid-cols-[var(--stub)_1fr] overflow-hidden rounded-2xl bg-muted ring-ring outline-none ring-inset focus-visible:ring-2">
        <span className={cn("grid place-items-center border-r-2 border-dashed border-card text-2xl font-semibold text-white", inkOf(app.appId))} aria-hidden="true">
          {initials(app.name)}
        </span>
        <span className="flex min-w-0 flex-col justify-center gap-1 px-5 py-4">
          <span className="truncate text-section transition-colors group-hover:text-brand-ink">{app.name}</span>
          <span className="truncate text-sm text-muted-foreground">{ways.join(t("common.listComma"))}</span>
          <span className="text-sm text-muted-foreground">{t(app.signUp.length > 0 ? "overview.signUpOpen" : "overview.signUpClosed")}</span>
        </span>
      </Link>
    </li>
  );
}
