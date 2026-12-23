import "@/zod";
import { renderConsole } from "@luminyra/console/console";
import { type ConsoleMutationMeta, createQueryClient } from "@luminyra/console/lib/query";
import { startTheme } from "@luminyra/console/theme-provider";

import { productArt } from "./product-art";
import { App, expireSession } from "@/app";
import { Raw } from "@/components/raw";
import { ready } from "@/i18n";
import { ApiError } from "@/lib/api";
import "sonner/dist/styles.css";
import "@/styles.css";

declare module "@tanstack/react-query" {
  interface Register {
    mutationMeta: ConsoleMutationMeta;
  }
}

startTheme("ward");
// The active language is loaded before the first render, so no raw
// keys show while another language's chunk arrives.
await ready;
renderConsole(<App />, { product: { name: "ward", ...productArt, errorAction: (error) => error instanceof ApiError && error.raw && <Raw className="mt-1.5">{error.raw}</Raw> }, queryClient: createQueryClient({ onExpired: expireSession }) });
