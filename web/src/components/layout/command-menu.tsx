import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Command } from "cmdk";
import { cn } from "cn";
import { Clock, CornerDownLeft, Languages, LogOut, type LucideIcon, Monitor, Moon, Palette, Plus, Search, Sun, UserRound } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { AppMark } from "@/components/app-mark";
import { nav } from "@/components/layout/nav";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { Kbd } from "@/components/ui/kbd";
import { useSession } from "@/context/session";
import { type Theme, useTheme } from "@/context/theme-provider";
import { useCurrentApp } from "@/hooks/use-current-app";
import { type Language, languages } from "@/i18n";
import { accents } from "@/lib/accent";
import { api, appPath, nameOf, type User } from "@/lib/api";
import { match } from "@/lib/finder";
import { appsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

// A Hit is a place the menu can open that is kept as opened recently.
interface Hit {
  title: string;
  sub?: string;
  path: string;
}

// The places opened last are kept in the browser, newest first, and
// offered before anything is typed.
const recentKey = "ward.recent";

function readRecent(): Hit[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(recentKey) ?? "[]");
    return Array.isArray(v) ? (v as Hit[]).filter((h) => typeof h?.path === "string").slice(0, 5) : [];
  } catch {
    return [];
  }
}

// CommandMenu finds a page, an app, or a user of the current app by their
// whole email address, username or phone number, which is how ward looks
// users up, and changes the console's preferences.
export default function CommandMenu({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const { signOut } = useSession();
  const { setTheme, setAccent } = useTheme();
  const navigate = useNavigate();
  const app = useCurrentApp();
  const apps = useQuery(appsQuery).data ?? [];
  const [query, setQuery] = useState("");
  const [recent, setRecent] = useState(readRecent);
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

  const close = (next: boolean) => {
    onOpenChange(next);
    if (!next) setQuery("");
    else setRecent(readRecent());
  };
  const go = (hit: Hit, keep = true) => {
    if (keep) localStorage.setItem(recentKey, JSON.stringify([hit, ...readRecent().filter((h) => h.path !== hit.path)].slice(0, 5)));
    close(false);
    void navigate({ to: hit.path as "/" });
  };
  const run = (action: () => unknown) => {
    close(false);
    void action();
  };
  const schemes: [Theme, string, LucideIcon][] = [
    ["light", t("nav.light"), Sun],
    ["dark", t("nav.dark"), Moon],
    ["system", t("nav.system"), Monitor],
  ];
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent showCloseButton={false} className="top-[12vh] max-w-[calc(100%-2rem)] translate-y-0 gap-0 overflow-hidden rounded-2xl! p-0 shadow-2xl ring-border sm:max-w-2xl">
        <DialogTitle className="sr-only">{t("finder.title")}</DialogTitle>
        <DialogDescription className="sr-only">{t("finder.description")}</DialogDescription>
        <Command loop filter={match} className="flex flex-col" label={t("finder.title")}>
          <div className="flex h-14 items-center gap-3 border-b px-5">
            <Search className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <Command.Input value={query} onValueChange={setQuery} placeholder={t("finder.placeholder")} className="h-full flex-1 bg-transparent text-base outline-none placeholder:text-muted-foreground" />
            <Kbd className="shrink-0">Esc</Kbd>
          </div>
          <Command.List className="max-h-[min(28rem,60vh)] scroll-py-2 overflow-y-auto overscroll-contain p-2 **:[[cmdk-group-heading]]:px-3 **:[[cmdk-group-heading]]:pt-3 **:[[cmdk-group-heading]]:pb-1.5 **:[[cmdk-group-heading]]:text-xs **:[[cmdk-group-heading]]:font-medium **:[[cmdk-group-heading]]:text-muted-foreground">
            <Command.Empty className="flex flex-col items-center gap-2 py-12 text-sm text-muted-foreground">
              <Search className="size-6 opacity-40" aria-hidden="true" />
              {t("finder.empty", { query: typed })}
            </Command.Empty>

            {!typed && recent.length > 0 && (
              <Command.Group heading={t("finder.recent")}>
                {recent.map((h) => (
                  <Row key={h.path} value={`recent ${h.path}`} keywords={[h.title]} icon={Clock} title={h.title} sub={h.sub} onSelect={() => go(h)} />
                ))}
              </Command.Group>
            )}

            {typed && (users.data?.length ?? 0) > 0 && app && (
              <Command.Group heading={t("finder.usersOf", { name: app.name })}>
                {users.data!.map((u) => (
                  <Row key={u.userId} value={`user ${u.userId}`} keywords={[nameOf(u), u.email, u.username, u.phone, typed]} icon={UserRound} title={nameOf(u)} sub={u.email || u.phone || u.username} badge={u.disabled ? t("users.disabled") : undefined} onSelect={() => go({ title: nameOf(u), sub: app.name, path: `/apps/${app.appId}/users/${u.userId}` })} />
                ))}
              </Command.Group>
            )}

            <Command.Group heading={t("finder.pages")}>
              {nav(app?.appId).flatMap((g) => g.items.map((item) => (
                <Row key={item.path} value={`page ${item.path}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} sub={g.title === "app" ? app?.name : undefined} onSelect={() => go({ title: "", path: item.path }, false)} />
              )))}
            </Command.Group>

            <Command.Group heading={t("nav.pages.apps")}>
              {apps.map((a) => (
                <Row key={a.appId} value={`app ${a.appId}`} keywords={[a.name, a.appId]} mark={<AppMark app={a} size="sm" />} title={a.name} sub={a.appId} onSelect={() => go({ title: a.name, path: `/apps/${a.appId}/users` })} />
              ))}
              <Row value="action create app" keywords={[t("apps.create"), "create", "app"]} icon={Plus} title={t("apps.create")} onSelect={() => run(() => navigate({ to: "/apps", search: { create: 1 } }))} />
            </Command.Group>

            <Command.Group heading={t("finder.preferences")}>
              {schemes.map(([value, label, Icon]) => (
                <Row key={value} value={`scheme ${value}`} keywords={[label, t("nav.appearance")]} icon={Icon} title={t("finder.scheme", { name: label })} onSelect={() => run(() => setTheme(value))} />
              ))}
              {accents
                .filter((a) => a !== "custom")
                .map((a) => (
                  <Row key={a} value={`accent ${a}`} keywords={[t(`accent.names.${a}`), t("accent.label")]} icon={Palette} title={t("accent.use", { name: t(`accent.names.${a}`) })} onSelect={() => run(() => setAccent(a))} />
                ))}
              {(Object.keys(languages) as Language[])
                .filter((lng) => lng !== i18n.resolvedLanguage)
                .map((lng) => (
                  <Row key={lng} value={`language ${lng}`} keywords={[languages[lng], t("nav.language")]} icon={Languages} title={t("finder.language", { name: languages[lng] })} onSelect={() => run(() => i18n.changeLanguage(lng))} />
                ))}
              <Row value="sign out" keywords={[t("nav.signOut")]} icon={LogOut} title={t("nav.signOut")} tone="destructive" onSelect={() => run(signOut)} />
            </Command.Group>
          </Command.List>
          <div className="flex items-center gap-4 border-t bg-muted/40 px-5 py-2.5 text-xs text-muted-foreground">
            <Hint keys={["↑", "↓"]}>{t("finder.move")}</Hint>
            <Hint keys={[<CornerDownLeft key="enter" className="size-3" />]}>{t("finder.openHint")}</Hint>
            <Hint keys={["Esc"]}>{t("finder.close")}</Hint>
            {!typed && <span className="ml-auto max-sm:hidden">{t("finder.tip")}</span>}
          </div>
        </Command>
      </DialogContent>
    </Dialog>
  );
}

// Row is one result: an icon in a tile, its title and a line under it, a
// badge, and the Enter key on the picked row.
function Row({ value, keywords, icon: Icon, mark, title, sub, badge, tone, onSelect }: { value: string; keywords?: string[]; icon?: LucideIcon; mark?: ReactNode; title: string; sub?: string; badge?: string; tone?: "destructive"; onSelect: () => void }) {
  return (
    <Command.Item
      value={value}
      keywords={keywords?.filter(Boolean)}
      onSelect={onSelect}
      className={cn("group flex cursor-pointer items-center gap-3 rounded-xl px-3 py-2 text-sm outline-none select-none data-[selected=true]:bg-brand-wash", tone === "destructive" && "text-destructive")}
    >
      {mark ? <span className="grid size-8 shrink-0 place-items-center">{mark}</span> : Icon && <span className={cn("grid size-8 shrink-0 place-items-center rounded-lg border bg-card text-muted-foreground group-data-[selected=true]:border-transparent group-data-[selected=true]:text-brand-ink", tone === "destructive" && "text-destructive group-data-[selected=true]:text-destructive")} aria-hidden="true">
        <Icon className="size-4" />
      </span>}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate font-medium">{title}</span>
        {sub && <span className="truncate text-xs text-muted-foreground">{sub}</span>}
      </span>
      {badge && <span className="shrink-0 rounded-full bg-destructive/10 px-2 py-0.5 text-xs font-medium text-destructive">{badge}</span>}
      <CornerDownLeft className="size-4 shrink-0 text-muted-foreground opacity-0 group-data-[selected=true]:opacity-100" aria-hidden="true" />
    </Command.Item>
  );
}

function Hint({ keys, children }: { keys: ReactNode[]; children: ReactNode }) {
  return (
    <span className="flex items-center gap-1.5">
      {keys.map((k, i) => (
        <Kbd key={i} className="min-w-5 justify-center">
          {k}
        </Kbd>
      ))}
      {children}
    </span>
  );
}
