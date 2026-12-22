import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Ban, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { SecretDialog } from "@/components/secret-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { When } from "@/components/when";
import { useSession } from "@/context/session";
import { api, appPath, enc, type SecretKey } from "@/lib/api";
import { qk } from "@/lib/query-keys";

const page = getRouteApi("/apps/$app/keys");

// SecretKeys are the credentials of an app's backend.
export function SecretKeys() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const { config } = useSession();
  const list = useQuery({ queryKey: qk.secretKeys(app), queryFn: () => api.get<{ secretKeys: SecretKey[] }>(appPath(app, "/secretKeys")).then((r) => r.secretKeys ?? []) });
  const create = useMutation({ mutationFn: () => api.post<{ secret: string }>(appPath(app, "/secretKeys")) });
  const col = columns<SecretKey>();
  const cols = col.columns([
    col.accessor("hint", { header: t("keys.key"), cell: ({ getValue }) => <code className="font-mono text-[13px]">sk_…{getValue()}</code> }),
    col.accessor("createTime", { header: t("common.created"), cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.accessor((k) => k.revokeTime ?? "", { id: "state", header: t("common.state"), cell: ({ getValue }) => (getValue() ? <Badge variant="secondary">{t("keys.revoked")}</Badge> : <Badge variant="success">{t("users.active")}</Badge>) }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: k } }) =>
        k.revokeTime ? null : (
          <ConfirmDialog
            trigger={<Button size="sm" variant="quietDanger"><Ban data-icon="inline-start" />{t("keys.revoke")}</Button>}
            description={t("keys.revokeConfirm", { hint: k.hint })}
            confirmLabel={t("keys.revoke")}
            onConfirm={() => api.post(appPath(app, `/secretKeys/${enc(k.keyId)}:revoke`))}
          />
        ),
    }),
  ]);
  const button = <Button disabled={create.isPending} onClick={app === config.client_id ? undefined : () => create.mutate()}><Plus />{t("keys.create")}</Button>;
  return (
    <>
      <PageHeader
        title={t("nav.pages.keys")}
        description={t("keys.description")}
        actions={app === config.client_id ? <ConfirmDialog trigger={button} description={t("keys.consoleConfirm")} confirmLabel={t("keys.create")} onConfirm={() => create.mutateAsync()} /> : button}
      />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(k) => k.keyId} data={list.data} loading={list.isLoading} empty={t("keys.none")} />
      </Card>
      <SecretDialog value={create.data?.secret ?? null} title={t("keys.created")} description={t("keys.createdHint")} onClose={() => create.reset()} />
    </>
  );
}
