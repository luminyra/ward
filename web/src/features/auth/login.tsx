import { LogIn } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ErrorAlert } from "@/components/error-alert";
import { passButton, PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";

// Login shows when a sign-in did not work out, and starts another. It has
// no form: signing in and up happen on ward's login page alone.
export function Login({ host, error, pending, onSignIn }: { host: string; error?: string; pending: boolean; onSignIn: () => void }) {
  const { t } = useTranslation();
  return (
    <PassPage title={t("login.title")}>
      <div>
        <h1 className="text-title md:text-[2.75rem] md:leading-tight">{t("login.title")}</h1>
        <p className="mt-2 text-base text-[light-dark(#e6edff,#b9c6e6)]">{t("login.hint", { host })}</p>
      </div>
      <ErrorAlert error={error} className="border-0 bg-[light-dark(#fff0ed,#3b1f2b)] text-[light-dark(#a11c12,#ffb4ab)]" />
      <Button className={passButton} autoFocus disabled={pending} onClick={onSignIn}>
        {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
        {t("login.submit")}
      </Button>
    </PassPage>
  );
}
