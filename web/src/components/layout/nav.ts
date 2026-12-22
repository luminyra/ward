import { AppWindow, Bot, Building2, KeyRound, LayoutDashboard, LogIn, type LucideIcon, Mail, Network, Settings, UserRound, Users, Webhook } from "lucide-react";

export type Page = "overview" | "apps" | "users" | "organizations" | "machines" | "signIn" | "providers" | "mail" | "webhooks" | "keys" | "settings" | "me";

export interface NavItem {
  path: string;
  label: Page;
  icon: LucideIcon;
}

export interface NavGroup {
  title?: "app" | "you";
  items: NavItem[];
}

// The pages of one app, under /apps/<id>.
const appPages: [string, Page, LucideIcon][] = [
  ["users", "users", Users],
  ["organizations", "organizations", Building2],
  ["machines", "machines", Bot],
  ["sign-in", "signIn", LogIn],
  ["providers", "providers", Network],
  ["mail", "mail", Mail],
  ["webhooks", "webhooks", Webhook],
  ["keys", "keys", KeyRound],
  ["settings", "settings", Settings],
];

// nav lists the console's pages: ward's own, those of the current app if
// there is one, and the operator's account.
export function nav(app?: string): NavGroup[] {
  return [
    {
      items: [
        { path: "/", label: "overview", icon: LayoutDashboard },
        { path: "/apps", label: "apps", icon: AppWindow },
      ],
    },
    ...(app ? [{ title: "app" as const, items: appPages.map(([path, label, icon]) => ({ path: `/apps/${app}/${path}`, label, icon })) }] : []),
    { title: "you", items: [{ path: "/me", label: "me", icon: UserRound }] },
  ];
}

// within says whether a page is an item's own or one below it. The list of
// apps is not above the pages of an app, which have items of their own.
export function within(pathname: string, path: string): boolean {
  if (path === "/" || path === "/apps") return pathname === path;
  return pathname === path || pathname.startsWith(`${path}/`);
}
