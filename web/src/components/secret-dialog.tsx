import { TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { CopyButton } from "@/components/copy-button";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";

// SecretDialog shows what ward tells only once: a secret key, a webhook's
// secret, an enrollment code. It closes by its button alone, so that a
// stray click does not lose the secret.
export function SecretDialog({ value, title, description, onClose, children }: { value: string | null; title: string; description: string; onClose: () => void; children?: ReactNode }) {
  const { t } = useTranslation();
  return (
    <Dialog open={value !== null} onOpenChange={(open, details) => !open && details.reason === "escape-key" && onClose()}>
      <DialogContent showCloseButton={false} className="sm:max-w-xl *:min-w-0">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-2">
          <div className="flex items-center gap-2">
            <code className="flex-1 overflow-x-auto rounded-lg border bg-muted px-3 py-2.5 font-mono text-[13px] whitespace-pre">{value}</code>
            <CopyButton value={value ?? ""} />
          </div>
          <p className="flex items-center gap-1.5 text-xs text-warning">
            <TriangleAlert className="size-3.5" aria-hidden="true" />
            {t("secret.once")}
          </p>
        </div>
        {children}
        <DialogFooter>
          <Button onClick={onClose}>{t("secret.saved")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
