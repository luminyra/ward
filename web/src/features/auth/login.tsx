import { LogIn } from "lucide-react";
import { motion } from "motion/react";
import { useTranslation } from "react-i18next";

import { ErrorAlert } from "@/components/error-alert";
import { Logo } from "@/components/logo";
import { ease } from "@/components/motion";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";

// Login sends the operator to ward's own login page.
export function Login({ host, error, pending, onSignIn }: { host: string; error?: string; pending: boolean; onSignIn: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="grid min-h-svh lg:grid-cols-[1.1fr_1fr]">
      <title>{`${t("login.title")} · ward`}</title>
      <aside className="relative hidden overflow-hidden bg-muted lg:block" aria-hidden="true">
        <motion.img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" className="absolute inset-0 size-full object-cover" initial={{ opacity: 0, scale: 1.04 }} animate={{ opacity: 1, scale: 1 }} transition={{ duration: 0.9, ease }} />
        <div className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-[#182540]/80 to-transparent p-10 pt-32 text-white">
          <p className="text-title">ward</p>
          <p className="mt-1 max-w-sm text-[15px] text-white/90">{t("login.pitch")}</p>
        </div>
      </aside>
      <div className="flex items-center justify-center px-4 py-10">
        <motion.div initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.24 }} className="flex w-full max-w-md flex-col gap-6 rounded-2xl bg-card p-8 shadow-soft ring-1 ring-border sm:p-10">
          <Logo className="size-10" />
          <div>
            <h1 className="text-title">{t("login.title")}</h1>
            <p className="mt-1 text-sm text-muted-foreground">{t("login.hint", { host })}</p>
          </div>
          <ErrorAlert error={error} />
          <Button autoFocus disabled={pending} onClick={onSignIn}>
            {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
            {t("login.submit")}
          </Button>
        </motion.div>
      </div>
    </div>
  );
}
