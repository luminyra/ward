import { AppMark } from "@luminyra/console/app-mark";
import { CommandPalette, PaletteGroup, PaletteRow } from "@luminyra/console/command-palette";
import { useHost } from "@luminyra/console/embed";
import type { CommandMenuProps } from "@luminyra/console/shell";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Plus, UserRound } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useCurrentApp } from "@/hooks/use-current-app";
import { api, appPath, nameOf, type User } from "@/lib/api";
import { appsQuery, markOf } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

// CommandMenu finds a page, an app, or a user of the current app by their
// whole email address, username or phone number, which is how ward looks
// users up, and changes the console's preferences. A unified console has the
// apps itself.
export default function CommandMenu({ open, onOpenChange }: CommandMenuProps) {
  const { t } = useTranslation();
  const { signOut } = useSession();
  const navigate = useNavigate();
  const hosted = !!useHost();
  const app = useCurrentApp();
  const apps = useQuery(appsQuery).data ?? [];
  const [query, setQuery] = useState("");
  const typed = query.trim();
  // A user is looked up once the typing pauses.
  const [identifier, setIdentifier] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setIdentifier(typed), 300);
    return () => clearTimeout(timer);
  }, [typed]);
  const users = useQuery({
    queryKey: [...qk.users(app?.appId ?? "", identifier), "find"],
    queryFn: () => api.get<{ users: User[] }>(appPath(app!.appId, "/users"), { identifier }).then((r) => r.users ?? []),
    enabled: open && !!app && identifier.length > 2,
  });
  return (
    <CommandPalette open={open} onOpenChange={onOpenChange} query={query} onQueryChange={setQuery} tip={t("finder.tip")} onSignOut={signOut}>
      {typed && (users.data?.length ?? 0) > 0 && app && (
        <PaletteGroup heading={t("finder.usersOf", { name: app.name })}>
          {users.data!.map((u) => (
            <PaletteRow key={u.userId} value={`user ${u.userId}`} keywords={[nameOf(u), u.email, u.username, u.phone, typed]} icon={UserRound} title={nameOf(u)} sub={u.email || u.phone || u.username} badge={u.disabled ? t("users.disabled") : undefined} opens={{ title: nameOf(u), sub: app.name, path: `/apps/${app.appId}/users/${u.userId}` }} />
          ))}
        </PaletteGroup>
      )}

      <PaletteGroup heading={t("finder.pages")}>
        {nav(app?.appId).flatMap((g) => g.items.map((item) => (
          <PaletteRow key={item.path} value={`page ${item.path}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} sub={g.title === "app" ? app?.name : undefined} opens={{ path: item.path }} />
        )))}
      </PaletteGroup>

      <PaletteGroup heading={t("nav.pages.apps")}>
        {!hosted && apps.map((a) => (
          <PaletteRow key={a.appId} value={`app ${a.appId}`} keywords={[a.name, a.appId]} mark={<AppMark {...markOf(a)} size="sm" beside />} title={a.name} sub={a.appId} opens={{ title: a.name, path: `/apps/${a.appId}/users` }} />
        ))}
        <PaletteRow value="action create app" keywords={[t("apps.create"), "create", "app"]} icon={Plus} title={t("apps.create")} runs={() => navigate({ to: "/apps", search: { create: 1 } })} />
      </PaletteGroup>
    </CommandPalette>
  );
}
