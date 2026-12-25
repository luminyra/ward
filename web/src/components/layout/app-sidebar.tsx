import { AppMark } from "@luminyra/console/app-mark";
import { useHost } from "@luminyra/console/embed";
import { Sidebar, switcherTrigger } from "@luminyra/console/sidebar";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { useSidebar } from "@luminyra/console/ui/sidebar";
import { useQuery } from "@tanstack/react-query";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { Check, ChevronsUpDown, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { nav, within } from "@/components/layout/nav";
import { useCurrentApp } from "@/hooks/use-current-app";
import type { App } from "@/lib/api";
import { appsQuery, markOf } from "@/lib/queries";

// AppSwitcher picks the app whose pages follow it. It stays on the same
// page of the other app, or on its list when an item of it is open.
function AppSwitcher({ current }: { current: App }) {
  const { t } = useTranslation();
  const { setOpenMobile } = useSidebar();
  const apps = useQuery(appsQuery).data ?? [];
  const navigate = useNavigate();
  const pathname = useLocation({ select: (l) => l.pathname });
  const page = /^\/apps\/[^/]+\/([^/]+)/.exec(pathname)?.[1] ?? "users";
  const open = (path: string) => {
    setOpenMobile(false);
    void navigate({ to: path as "/" });
  };
  return (
    <DropdownMenu>
      <DropdownMenuTrigger aria-label={t("nav.switchApp", { name: current.name })} className={switcherTrigger}>
        <AppMark {...markOf(current)} size="sm" beside />
        <span className="min-w-0 flex-1 truncate font-medium group-data-[collapsible=icon]:hidden">{current.name}</span>
        <ChevronsUpDown className="size-4 shrink-0 text-sidebar-muted group-data-[collapsible=icon]:hidden" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-h-96 min-w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel>{t("nav.pages.apps")}</DropdownMenuLabel>
          {apps.map((a) => (
            <DropdownMenuItem key={a.appId} onClick={() => open(`/apps/${a.appId}/${page}`)}>
              <AppMark {...markOf(a)} size="xs" beside />
              <span className="truncate">{a.name}</span>
              {a.appId === current.appId && <Check className="ml-auto" />}
            </DropdownMenuItem>
          ))}
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem onClick={() => { setOpenMobile(false); void navigate({ to: "/apps", search: { create: 1 } }); }}>
          <Plus />
          {t("apps.create")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const hosted = !!useHost();
  const app = useCurrentApp();
  const pathname = useLocation({ select: (l) => l.pathname });
  const groups = nav(app?.appId).map((group) => ({
    title: group.title && t(`nav.groups.${group.title}`),
    head: group.title === "app" && app && !hosted && <AppSwitcher current={app} />,
    items: group.items.map((item) => ({ to: item.path, label: t(`nav.pages.${item.label}`), icon: item.icon, active: within(pathname, item.path) })),
  }));
  return <Sidebar tagline={t("nav.tagline")} groups={groups} />;
}
