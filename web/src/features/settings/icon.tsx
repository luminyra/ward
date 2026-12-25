import { AppMark } from "@luminyra/console/app-mark";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { Row } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Spinner } from "@luminyra/console/ui/spinner";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import { ImageUp, Trash2 } from "lucide-react";
import { type DragEvent, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { UserName } from "@/components/user-name";
import { useSession } from "@/context/session";
import { api, type App, type AppEvent, appPath } from "@/lib/api";
import { iconTypes, readIcon } from "@/lib/icon-file";
import { appEventsQuery, useAppMark } from "@/lib/queries";

// Icon is the app's icon: a file is picked or dropped, looked at in the sizes
// that the consoles show, and saved.
export function Icon({ app }: { app: App }) {
  const { t } = useTranslation();
  const mark = useAppMark();
  const input = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const [picked, setPicked] = useState<string | null>(null);
  const [problem, setProblem] = useState("");
  // The last file picked is the one that counts, whichever is read first.
  const turn = useRef(0);
  const save = useAction({
    mutationFn: (image: string) => api.post(appPath(app.appId, ":setIcon"), { image: image.slice(image.indexOf(",") + 1) }),
    meta: { inline: true },
    onSuccess: () => {
      setPicked(null);
      toast.success(t("common.saved"));
    },
  });
  const pick = async (file: File | undefined) => {
    if (!file || save.isPending) return;
    const mine = ++turn.current;
    const read = await readIcon(file);
    if (mine !== turn.current) return;
    save.reset();
    setPicked("url" in read ? read.url : null);
    setProblem("problem" in read ? t(`settings.iconProblem.${read.problem}`) : "");
  };
  // A file that misses the box would open in place of the console.
  useEffect(() => {
    const stay = (e: Event) => e.preventDefault();
    window.addEventListener("dragover", stay);
    window.addEventListener("drop", stay);
    return () => {
      window.removeEventListener("dragover", stay);
      window.removeEventListener("drop", stay);
    };
  }, []);
  const shown = { ...mark(app), ...(picked && { icon: picked }) };
  return (
    <Row title={t("settings.icon")} description={t("settings.iconHint")}>
      <div className="flex flex-col gap-4">
        <div
          role="group"
          aria-label={t("settings.icon")}
          onDragEnter={() => setOver(true)}
          onDragOver={() => setOver(true)}
          onDragLeave={(e: DragEvent<HTMLDivElement>) => !e.currentTarget.contains(e.relatedTarget as Node | null) && setOver(false)}
          onDrop={(e: DragEvent<HTMLDivElement>) => {
            setOver(false);
            void pick(e.dataTransfer.files[0]);
          }}
          className={cn("flex flex-wrap items-center gap-x-5 gap-y-4 rounded-xl border border-dashed p-4 transition-colors", over && "border-brand bg-brand-wash")}
        >
          <span className="flex items-end gap-2.5">
            <AppMark {...shown} className="size-16 text-2xl" />
            <AppMark {...shown} size="sm" beside />
            <AppMark {...shown} size="xs" beside />
          </span>
          <div className="flex min-w-0 flex-1 basis-56 flex-col items-start gap-2">
            <div className="flex flex-wrap items-center gap-2">
              {picked ? (
                <>
                  <Button disabled={save.isPending} onClick={() => save.mutate(picked)}>
                    {save.isPending && <Spinner />}
                    {t("common.save")}
                  </Button>
                  <Button variant="ghost" disabled={save.isPending} onClick={() => { setPicked(null); save.reset(); }}>
                    {t("common.discard")}
                  </Button>
                </>
              ) : (
                <>
                  <Button variant="outline" onClick={() => input.current?.click()}>
                    <ImageUp />
                    {t(app.iconUrl ? "settings.iconReplace" : "settings.iconUpload")}
                  </Button>
                  {app.iconUrl && (
                    <ConfirmDialog
                      trigger={<Button variant="ghost"><Trash2 />{t("settings.iconRemove")}</Button>}
                      title={t("settings.iconRemoveTitle", { name: app.name })}
                      description={t("settings.iconRemoveAsk")}
                      confirmLabel={t("settings.iconRemove")}
                      onConfirm={() => api.post(appPath(app.appId, ":removeIcon"))}
                    />
                  )}
                </>
              )}
            </div>
            <p className="text-xs text-pretty text-muted-foreground">{t("settings.iconLimits")}</p>
          </div>
          <input
            ref={input}
            type="file"
            accept={iconTypes.join(",")}
            hidden
            onChange={(e) => {
              void pick(e.target.files?.[0]);
              // The same file may be picked again.
              e.target.value = "";
            }}
          />
        </div>
        <ErrorAlert error={save.error ?? (problem || null)} />
        <Changes app={app.appId} />
      </div>
    </Row>
  );
}

const told = { icon_set: "settings.iconSet", icon_removed: "settings.iconRemoved" } as const;

// Changes are the last of them, and who made each.
function Changes({ app }: { app: string }) {
  const { t } = useTranslation();
  const { config } = useSession();
  const events = (useQuery(appEventsQuery(app)).data ?? []).filter((e): e is AppEvent & { type: keyof typeof told } => e.type in told);
  if (events.length === 0) return null;
  return (
    <ul aria-label={t("settings.iconChanges")} className="flex flex-col gap-1.5 text-xs text-muted-foreground">
      {events.map((e) => (
        <li key={`${e.time} ${e.type}`} className="flex flex-wrap gap-x-2">
          <span>{t(told[e.type])}</span>
          <span className="text-foreground">{e.userId ? <UserName app={config.client_id} id={e.userId} bare /> : t("settings.byToken")}</span>
          <When value={e.time} />
        </li>
      ))}
    </ul>
  );
}
