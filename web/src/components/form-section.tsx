import { useMutation } from "@tanstack/react-query";
import type { ReactNode } from "react";
import type { FieldValues, UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ErrorAlert } from "@/components/error-alert";
import { Row } from "@/components/section";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";

// FormSection is a row of settings saved together. Its form takes its
// values from the server, so that it follows them once they are saved, and
// offers to save once something changed.
export function FormSection<T extends FieldValues, R>({ form, title, description, aside, onSubmit, children }: { form: UseFormReturn<T, unknown, R>; title: string; description?: ReactNode; aside?: ReactNode; onSubmit: (values: R) => Promise<unknown>; children: ReactNode }) {
  const { t } = useTranslation();
  const submit = useMutation({ mutationFn: onSubmit, meta: { inline: true }, onSuccess: () => toast.success(t("common.saved")) });
  const dirty = form.formState.isDirty;
  return (
    <Row title={title} description={description} aside={aside}>
      <form noValidate onSubmit={form.handleSubmit((values) => submit.mutate(values))} className="flex flex-col gap-5">
        <FieldGroup className="gap-5">{children}</FieldGroup>
        <ErrorAlert error={submit.error} />
        {dirty && (
          <div className="flex items-center gap-2">
            <Button type="submit" disabled={submit.isPending}>
              {submit.isPending && <Spinner />}
              {t("common.save")}
            </Button>
            <Button type="button" variant="ghost" onClick={() => { form.reset(); submit.reset(); }}>
              {t("common.discard")}
            </Button>
          </div>
        )}
      </form>
    </Row>
  );
}
