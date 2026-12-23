import { useTranslation } from "react-i18next";

import { useWayName } from "@/components/icons";
import { useSession } from "@/context/session";

import type { App } from "./api";
import { type Way, waysOf } from "./sign-in-flow";

// useConsoleWays gives what to say before an app becomes next, if this console
// itself signs in at it and a way in goes: administrators may not get back in.
export function useConsoleWays(): (app: App, next: App) => string | undefined {
  const { t } = useTranslation();
  const { config } = useSession();
  const name = useWayName();
  return (app, next) => {
    const names = (list: Way[]) => list.map(name).join(t("common.listComma"));
    const left = waysOf(next);
    const gone = waysOf(app).filter((w) => !left.some((l) => l.id === w.id));
    if (app.appId !== config.client_id || gone.length === 0) return undefined;
    return left.length ? t("ways.goneConsole", { ways: names(gone), left: names(left) }) : t("ways.goneConsoleAll", { ways: names(gone) });
  };
}
