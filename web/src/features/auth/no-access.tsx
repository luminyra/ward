import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

import { passButton, PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";

// NoAccess is what someone signed in at ward sees when ward turns them
// away: they hold none of the roles that make an operator (ward's
// console.roles).
export function NoAccess({ message, onSignOut }: { message: string; onSignOut: () => void }) {
  const { t } = useTranslation();
  return (
    <PassPage title={t("noAccess.title")}>
      <div>
        <h1 className="text-title md:text-[2.75rem] md:leading-tight">{t("noAccess.title")}</h1>
        <p className="mt-3 text-base text-[light-dark(#e6edff,#b9c6e6)]">{t("noAccess.description")}</p>
        <p className="mt-3 text-sm text-[light-dark(#e6edff,#b9c6e6)]">{message}</p>
      </div>
      <Button className={passButton} onClick={onSignOut}>
        <LogOut data-icon="inline-start" />
        {t("noAccess.signOut")}
      </Button>
    </PassPage>
  );
}
