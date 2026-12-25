import { useTranslation } from "react-i18next";

import { ApiError } from "@/lib/api";

// errorAction is an answer as it came, beneath what the console says of it.
export const errorAction = (error: unknown) => error instanceof ApiError && error.raw && <Raw className="mt-1.5">{error.raw}</Raw>;

// Raw keeps an answer as it came at hand under the console's words, for whoever looks
// into it or reports it.
export function Raw({ children, className }: { children: string; className?: string }) {
  const { t } = useTranslation();
  return (
    <details className={className}>
      <summary className="w-fit cursor-pointer rounded-sm text-xs text-muted-foreground outline-ring select-none hover:text-foreground focus-visible:outline-2">{t("errors.raw")}</summary>
      <code className="mt-1 block max-h-40 overflow-auto rounded-md bg-muted px-2 py-1.5 font-mono text-xs break-words whitespace-pre-wrap text-foreground">{children}</code>
    </details>
  );
}
