import { Crumbs } from "@luminyra/console/crumbs";
import { useQuery } from "@tanstack/react-query";
import { useLocation } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { nameOf } from "@/lib/api";
import { machineQuery, organizationQuery, useApp, userQuery } from "@/lib/queries";

// useDetail names the item a detail page is of: a user, an organization
// or a machine of an app.
function useDetail(app: string, page: string, id: string): string {
  const user = useQuery({ ...userQuery(app, id), enabled: page === "users" && id !== "" });
  const organization = useQuery({ ...organizationQuery(app, id), enabled: page === "organizations" && id !== "" });
  const machine = useQuery({ ...machineQuery(app, id), enabled: page === "machines" && id !== "" });
  return (user.data && nameOf(user.data)) || organization.data?.name || machine.data?.displayName || id.slice(0, 16);
}

// AppCrumbs names the app, the page and, on a detail page, the item. Pages
// outside an app are named by their title alone.
export function AppCrumbs() {
  const { t } = useTranslation();
  const pathname = useLocation({ select: (l) => l.pathname });
  const [, , id = "", slug = "", item = ""] = pathname.split("/");
  const app = useApp(id);
  const detail = useDetail(id, slug, decodeURIComponent(item));
  const page = nav(id).flatMap((g) => g.items).find((i) => i.path === `/apps/${id}/${slug}`);
  if (!app || !page) return null;
  const list = { label: t(`nav.pages.${page.label}`), to: page.path };
  return <Crumbs items={[{ label: t("nav.pages.apps"), to: "/apps" }, { label: app.name }, list, ...(item ? [{ label: detail }] : [])]} back={item ? list : undefined} />;
}
