import { relative } from "@luminyra/console/lib/format";
import { moreLink, Todo } from "@luminyra/console/overview";
import { useQueries } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { KeyRound } from "lucide-react";
import { useTranslation } from "react-i18next";

import type { App } from "@/lib/api";
import { hints } from "@/lib/attention";
import { expiring } from "@/lib/expiry";
import { firstMachinesQuery } from "@/lib/queries";

// useWaiting reads the first page of each app's machines, more saying that
// there are others or that some were not read, and finds what waits for
// somebody: keys that run out, and settings worth a look.
export function useWaiting(apps: App[]) {
  const lists = useQueries({ queries: apps.map((a) => firstMachinesQuery(a.appId)) });
  return {
    machines: lists.flatMap((q) => q.data?.items ?? []),
    more: lists.some((q) => q.data?.next || q.isError),
    loading: lists.some((q) => q.isPending),
    error: lists.find((q) => q.isError)?.error ?? null,
    unread: apps.length > 0 && lists.every((q) => q.isError),
    keys: apps.flatMap((app, i) => expiring(lists[i]?.data?.items ?? []).map((k) => ({ app, ...k }))),
    settings: apps.flatMap((app) => hints(app).map((hint) => ({ app, hint }))),
  };
}

// Waiting is each of those, and where it is dealt with.
export function Waiting({ keys, settings }: Pick<ReturnType<typeof useWaiting>, "keys" | "settings">) {
  const { t } = useTranslation();
  return (
    <>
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
    </>
  );
}
