import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { When } from "@luminyra/console/when";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Ban, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Named } from "@/components/icons";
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
    col.accessor("hint", { header: t("keys.key"), cell: ({ getValue }) => <Named kind="credential"><code className="font-mono text-[13px]">sk_…{getValue()}</code></Named> }),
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
      <Card className="py-0">
        <DataTable error={list.error} columns={cols} rowId={(k) => k.keyId} data={list.data} loading={list.isLoading} empty={t("keys.none")} />
      </Card>
      <SecretDialog value={create.data?.secret ?? null} title={t("keys.created")} description={t("keys.createdHint")} onClose={() => create.reset()} />
    </>
  );
}
