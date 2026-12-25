import "@/zod";
import { renderConsole } from "@luminyra/console/console";
import { startI18n } from "@luminyra/console/lib/i18n";
import { startTheme } from "@luminyra/console/theme-provider";

import { App, expireSession } from "@/app";
import { texts } from "@/i18n";
import { product, queryClient } from "@/own";
import "sonner/dist/styles.css";
import "@/styles.css";

startTheme("ward");
// The active language is loaded before the first render, so no raw
// keys show while another language's chunk arrives.
await startI18n({ name: "ward", ...texts });
renderConsole(<App />, { product, i18n: texts.i18n, queryClient: queryClient(expireSession) });
