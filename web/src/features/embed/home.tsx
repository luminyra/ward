import { HomeBody, Unserved, useHost } from "@luminyra/console/embed";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { useWaiting, Waiting } from "@/features/overview/waiting";
import { appsQuery } from "@/lib/queries";

// Home is ward on the first page of a unified console: its apps and machines,
// or how the picked app stands, and what waits for somebody. The apps are read
// with the session; the machines are a request for each app.
export function Home() {
  const { t, i18n } = useTranslation();
  const only = useHost()?.app;
  const list = useQuery(appsQuery);
  const apps = (list.data ?? []).filter((a) => !only || a.appId === only);
  const { machines, more, loading, error, unread, keys, settings } = useWaiting(apps);
  if (only && list.data && !apps.length) return <Unserved />;
  const count = (n: number) => `${n.toLocaleString(i18n.resolvedLanguage)}${more ? "+" : ""}`;
  const open = apps.filter((a) => a.signUp.length > 0).length;
  const held = { label: t("overview.figures.machines"), value: count(machines.length) };
  return (
    <>
      {error && !unread && <ErrorAlert error={error} className="m-4 w-auto sm:m-5" />}
      <HomeBody
        loading={list.isPending || loading}
        error={list.data ? (unread ? error : null) : list.error}
        figures={
          only
            ? [
                { label: t("signIn.signUpTitle"), value: t(open ? "apps.signUpOpen" : "apps.signUpClosed") },
                held,
                { label: t("embedded.expiring"), value: count(keys.length), tone: keys.length ? "warn" : undefined },
              ]
            : [{ label: t("overview.figures.apps"), value: apps.length.toLocaleString(i18n.resolvedLanguage) }, { label: t("overview.figures.open"), value: open.toLocaleString(i18n.resolvedLanguage) }, held]
        }
        count={keys.length + settings.length}
        done={t("overview.todoNone")}
      >
        <Waiting keys={keys} settings={settings} />
      </HomeBody>
    </>
  );
}
