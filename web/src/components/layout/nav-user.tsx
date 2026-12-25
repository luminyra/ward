import { DropdownMenuItem } from "@luminyra/console/ui/dropdown-menu";
import { UserMenu } from "@luminyra/console/user-menu";
import { Link } from "@tanstack/react-router";
import { UserRound } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { nameOf } from "@/lib/api";

// NavUser is the header's user menu: who is signed in to which ward, and
// their own account.
export function NavUser() {
  const { t } = useTranslation();
  const { me, config, signOut } = useSession();
  const host = new URL(config.issuer).host;
  return (
    <UserMenu who={{ name: nameOf(me), line: t("roles.admin"), details: [...new Set([me.email || host, host])] }} onSignOut={signOut}>
      <DropdownMenuItem render={<Link to="/me" />}>
        <UserRound />
        {t("nav.pages.me")}
      </DropdownMenuItem>
    </UserMenu>
  );
}
