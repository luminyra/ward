import { z } from "zod";

import { i18n } from "./text.ts";

// Form fields hold text as typed; these schemas check it and turn it into
// the values the API takes. Their messages follow the console's language.

// required is text that may not be blank.
export const required = z
  .string()
  .trim()
  .min(1, { error: () => i18n.t("forms.required") });

// whole is a whole number up to max, or undefined when the field is empty.
export function whole(max = 2147483647) {
  return z
    .string()
    .trim()
    .regex(/^\d*$/, { error: () => i18n.t("forms.whole") })
    .transform((v) => (v === "" ? undefined : Number(v)))
    .refine((n) => n === undefined || n <= max, { error: () => i18n.t("forms.atMost", { max }) });
}

// url is an absolute URL, or empty.
export const url = z
  .string()
  .trim()
  .refine((v) => !v || URL.canParse(v), { error: () => i18n.t("forms.url") });

// password is a new one, by ward's own rule of length; ward also refuses
// passwords known from breaches when it is set to.
export const password = z.string().min(12, { error: () => i18n.t("forms.password") });
