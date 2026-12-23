import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Button } from "@luminyra/console/ui/button";
import { Checkbox } from "@luminyra/console/ui/checkbox";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { api, type App, appPath } from "@/lib/api";
import { useConsoleWays } from "@/lib/console-ways";

const methods = ["password", "code"] as const;

// MethodsEdit turns an app's own ways to sign in on and off without leaving
// the graph. It takes effect at once, so taking one away says first who it
// locks out, and its button says what it does. In the console's own app it is
// confirmed once more.
export function MethodsEdit({ app, onDone }: { app: App; onDone: () => void }) {
  const { t } = useTranslation();
  const warn = useConsoleWays();
  const [asking, setAsking] = useState(false);
  const id = useId();
  const [on, setOn] = useState(app.signIn);
  const names = (list: readonly string[]) => list.map((m) => t(`signIn.methods.${m as "password"}`)).join(t("common.listComma"));
  const gone = methods.filter((m) => app.signIn.includes(m) && !on.includes(m));
  const changed = gone.length > 0 || on.some((m) => !app.signIn.includes(m));
  const danger = warn(app, { ...app, signIn: on });
  const save = useMutation({
    mutationFn: () => api.post(appPath(app.appId, ":setSignIn"), { methods: on }),
    meta: { inline: true },
    onSuccess: () => {
      toast.success(t("ways.saved", { name: app.name }));
      onDone();
    },
  });
  return (
    <form
      className="flex flex-col gap-3 border-t pt-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (!changed || !on.length) return;
        if (danger) setAsking(true);
        else save.mutate();
      }}
    >
      <fieldset className="flex flex-col gap-2" aria-describedby={`${id}-note`}>
        <legend className="mb-2 text-sm font-medium">{t("signIn.methodsTitle")}</legend>
        {methods.map((m) => (
          <label key={m} htmlFor={`${id}-${m}`} className="flex w-fit cursor-pointer items-center gap-2.5 text-sm">
            <Checkbox id={`${id}-${m}`} checked={on.includes(m)} onCheckedChange={(checked) => setOn(checked ? [...on, m] : on.filter((x) => x !== m))} />
            {t(`signIn.methods.${m}`)}
          </label>
        ))}
      </fieldset>
      <p id={`${id}-note`} role="status" className={on.length === 0 ? "text-xs text-destructive" : gone.length ? "text-xs text-pretty text-warning" : "text-xs text-pretty text-muted-foreground"}>
        {on.length === 0 ? t("signIn.pickOne") : gone.length ? t("ways.gone", { ways: names(gone) }) : t("ways.atOnce")}
      </p>
      <ErrorAlert error={save.error} />
      <Button type="submit" size="sm" variant={gone.length && on.length ? "destructive" : "default"} disabled={!changed || !on.length || save.isPending} className="self-start">
        {save.isPending && <Spinner data-icon="inline-start" />}
        {gone.length && on.length ? t("ways.turnOff", { ways: names(gone) }) : t("common.save")}
      </Button>
      {danger && <ConfirmDialog open={asking} onOpenChange={setAsking} description={danger} confirmLabel={t("ways.turnOff", { ways: names(gone) })} onConfirm={() => save.mutateAsync()} done={null} />}
    </form>
  );
}
