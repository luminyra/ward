import "@/zod";
import { renderConsole } from "@luminyra/console/console";
import { type ConsoleMutationMeta, createQueryClient } from "@luminyra/console/lib/query";
import { startTheme } from "@luminyra/console/theme-provider";

import { productArt } from "./product-art";
import { App, expireSession } from "@/app";
import { ready } from "@/i18n";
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
renderConsole(<App />, { product: { name: "ward", ...productArt }, queryClient: createQueryClient({ onExpired: expireSession }) });
