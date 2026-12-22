import { useMutation } from "@tanstack/react-query";
import type { ReactNode } from "react";
import type { FieldValues, UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ErrorAlert } from "@/components/error-alert";
import { Section } from "@/components/section";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";

// FormSection is a card of settings saved together. Its form takes its
// values from the server, so that it follows them once they are saved.
export function FormSection<T extends FieldValues, R>({ form, title, description, onSubmit, children }: { form: UseFormReturn<T, unknown, R>; title: string; description?: ReactNode; onSubmit: (values: R) => Promise<unknown>; children: ReactNode }) {
  const { t } = useTranslation();
  const submit = useMutation({ mutationFn: onSubmit, meta: { inline: true }, onSuccess: () => toast.success(t("common.saved")) });
  const dirty = form.formState.isDirty;
  return (
    <Section title={title} description={description}>
      <form noValidate onSubmit={form.handleSubmit((values) => submit.mutate(values))} className="flex flex-1 flex-col gap-5">
        <FieldGroup className="gap-5">{children}</FieldGroup>
        <ErrorAlert error={submit.error} />
        <div className="mt-auto flex items-center justify-end gap-2 border-t pt-4">
          {dirty && (
            <Button type="button" variant="ghost" onClick={() => { form.reset(); submit.reset(); }}>
              {t("common.discard")}
            </Button>
          )}
          <Button type="submit" disabled={!dirty || submit.isPending}>
            {submit.isPending && <Spinner />}
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Section>
  );
}
