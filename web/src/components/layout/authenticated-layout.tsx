import { Shell } from "@luminyra/console/shell";
import { Outlet } from "@tanstack/react-router";
import { lazy } from "react";

import { AppCrumbs } from "@/components/layout/app-crumbs";
import { AppSidebar } from "@/components/layout/app-sidebar";
import { NavUser } from "@/components/layout/nav-user";
import { useAppOfPage } from "@/hooks/use-app-of-page";

// The command menu is its own chunk, loaded the first time it opens.
const CommandMenu = lazy(() => import("@/components/layout/command-menu"));

// AuthenticatedLayout is the signed-in console.
export function AuthenticatedLayout() {
  const agreed = useAppOfPage();
  return (
    <Shell sidebar={<AppSidebar />} menu={CommandMenu} user={<NavUser />}>
      <AppCrumbs />
      {agreed && <Outlet />}
    </Shell>
  );
}
