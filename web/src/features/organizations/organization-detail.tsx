import { zodResolver } from "@hookform/resolvers/zod";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { time } from "@luminyra/console/lib/format";
import { columns } from "@luminyra/console/lib/table";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { RowMenu } from "@luminyra/console/row-menu";
import { Section } from "@luminyra/console/section";
import { TagInput } from "@luminyra/console/tag-input";
import { Tags } from "@luminyra/console/tags";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Building2, Pencil, Trash2, UserMinus, UserPlus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { IdTicket, IdTicketSkeleton } from "@/components/id-ticket";
import { UserName, UserPicker } from "@/components/user-name";
import { api, enc, type Member, type Organization } from "@/lib/api";
import { joinList, splitList } from "@/lib/lines";
import { membersQuery, organizationQuery, usePages } from "@/lib/queries";
import { required } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/organizations/$organization");

// OrganizationDetail is an organization and its members, each with their
// roles in it.
export function OrganizationDetail() {
  const { t } = useTranslation();
  const { app, organization: id } = page.useParams();
  const navigate = page.useNavigate();
  const o = useQuery(organizationQuery(app, id));
  const list = usePages(membersQuery(app, id));
  const [renaming, setRenaming] = useState(false);
  // null is closed, a member is edited, and "new" adds one.
  const [editing, setEditing] = useState<Member | "new" | null>(null);
  const path = `/v1/organizations/${enc(id)}`;
  const col = columns<Member>();
  const cols = col.columns([
    col.accessor("userId", { header: t("users.user"), meta: { className: "w-1/2 max-w-0" }, cell: ({ getValue }) => <UserName app={app} id={getValue()} /> }),
    col.accessor("roles", { header: t("users.roles"), cell: ({ getValue }) => <Tags items={getValue()} /> }),
    col.accessor("joinTime", { header: t("organizations.joined"), meta: { className: "max-sm:hidden @max-xl/table:hidden" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: m } }) => <RowMenu name={m.userId} onEdit={() => setEditing(m)} danger={{ label: t("common.remove"), icon: <UserMinus />, confirm: t("organizations.removeConfirm"), confirmLabel: t("common.remove"), onSelect: () => api.post(`${path}/members/${enc(m.userId)}:remove`, {}, app) }} />,
    }),
  ]);
  if (o.isError) return <ErrorAlert error={o.error} />;
  if (!o.data) return <IdTicketSkeleton />;
  return (
    <>
      <IdTicket
        name={o.data.name}
        icon={Building2}
        label={t("nav.pages.organizations")}
        facts={[
          [t("common.created"), time(o.data.createTime)],
          ["ID", <Copyable key="id" value={id} />],
        ]}
        actions={
          <RowMenu
            size="default"
            name={o.data.name}
            actions={[{ label: t("common.rename"), icon: <Pencil />, onSelect: () => setRenaming(true) }]}
            danger={{ label: t("common.delete"), icon: <Trash2 />, confirm: t("organizations.deleteConfirm", { name: o.data.name }), onSelect: async () => { await api.post(`${path}:delete`, {}, app); void navigate({ to: "/apps/$app/organizations", params: { app } }); } }}
          />
        }
      />
      <Section flush title={t("organizations.members")} description={t("organizations.membersHint")} action={<Button size="sm" onClick={() => setEditing("new")}><UserPlus />{t("organizations.add")}</Button>}>
        <DataTable error={list.error} columns={cols} rowId={(m) => m.userId} cursor={list.cursor} loading={list.loading} empty={t("organizations.noMembers")} />
      </Section>
      <Rename app={app} organization={o.data} open={renaming} onOpenChange={setRenaming} />
      <EditMember app={app} path={path} member={editing} onClose={() => setEditing(null)} />
    </>
  );
}

function Rename({ app, organization: o, open, onOpenChange }: { app: string; organization: Organization; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(z.object({ name: required.max(100) })), defaultValues: { name: o.name } });
  useResetOn(open, () => form.reset({ name: o.name }));
  return (
    <FormDialog form={form} open={open} onOpenChange={onOpenChange} title={t("common.renameTitle", { name: o.name })} onSubmit={(v) => api.post(`/v1/organizations/${enc(o.organizationId)}:rename`, v, app)}>
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
    </FormDialog>
  );
}

function EditMember({ app, path, member, onClose }: { app: string; path: string; member: Member | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const adding = member === "new";
  const form = useForm({ resolver: zodResolver(z.object({ user: required, roles: z.string() })), defaultValues: { user: "", roles: "" } });
  useResetOn(member, (m) => m && form.reset(m === "new" ? { user: "", roles: "" } : { user: m.userId, roles: joinList(m.roles) }));
  return (
    <FormDialog form={form} open={member !== null} onOpenChange={(open) => !open && onClose()} title={t(adding ? "organizations.add" : "organizations.edit")} submitLabel={adding ? t("common.add") : undefined} onSubmit={(v) => api.post(`${path}/members/${enc(v.user)}:set`, { roles: splitList(v.roles) }, app)}>
      {adding && (
        <FormField control={form.control} name="user" label={t("users.user")} description={t("users.pickHint")}>
          {({ id, value, onChange, "aria-invalid": invalid }) => <UserPicker id={id} app={app} value={value} onChange={onChange} aria-invalid={invalid} />}
        </FormField>
      )}
      <FormField control={form.control} name="roles" label={t("organizations.roles")} description={t("users.rolesFormat")}>
        {(field) => <TagInput {...field} mono placeholder="owner" />}
      </FormField>
    </FormDialog>
  );
}
