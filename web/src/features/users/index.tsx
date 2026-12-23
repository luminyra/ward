import { zodResolver } from "@hookform/resolvers/zod";
import { getRouteApi, Link } from "@tanstack/react-router";
import i18next from "i18next";
import { Search, UserPlus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { MemberAvatar } from "@/components/member-avatar";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Switch } from "@/components/ui/switch";
import { When } from "@/components/when";
import { api, appPath, nameOf, type User } from "@/lib/api";
import { usePages, usersQuery } from "@/lib/queries";
import { password } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/users");

// Users lists an app's users, oldest first, or the one with the whole
// email address, username or phone number typed in the box.
export function Users() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const { q = "" } = page.useSearch();
  const navigate = page.useNavigate();
  const list = usePages(usersQuery(app, q));
  const col = columns<User>();
  const cols = col.columns([
    col.display({ id: "name", header: t("users.user"), meta: { className: "w-[36%] max-w-0" }, cell: ({ row: { original: u } }) => <Who app={app} user={u} /> }),
    col.accessor("email", { header: t("users.email"), meta: { className: "w-[36%] max-w-0 max-sm:hidden" }, cell: ({ row: { original: u } }) => <Known value={u.email} verified={u.emailVerified} /> }),
    col.accessor("phone", { header: t("users.phone"), meta: { className: "max-sm:hidden @max-3xl/table:hidden" }, cell: ({ row: { original: u } }) => <Known value={u.phone} verified={u.phoneVerified} /> }),
    col.accessor("disabled", { header: t("common.state"), meta: { aside: true }, cell: ({ getValue }) => <UserState disabled={getValue()} /> }),
    col.accessor("createTime", { header: t("common.created"), meta: { align: "right", className: "max-sm:hidden" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.users")} description={t("users.description")} actions={<CreateUser app={app} />} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        {!list.error && <DataTable
          key={`${app} ${q}`}
          columns={cols}
          rowId={(u) => u.userId}
          cursor={list.cursor}
          loading={list.loading}
          empty={q ? t("users.notFound", { identifier: q }) : t("users.none")}
          toolbar={<FindUser key={q} value={q} onFind={(q) => void navigate({ to: "/apps/$app/users", params: { app }, search: q ? { q } : {}, replace: true })} />}
        />}
      </Card>
    </>
  );
}

// Who is a user in a row: their name over their username, or over their
// email address on a phone, where the other columns are left out.
function Who({ app, user: u }: { app: string; user: User }) {
  const name = nameOf(u);
  const sub = u.username !== name ? u.username : "";
  const phoneSub = u.email !== name && u.email ? u.email : sub || u.phone;
  return (
    <span className="flex min-w-0 items-center gap-3">
      <MemberAvatar name={name} size="sm" />
      <span className="flex min-w-0 flex-col leading-snug">
        <Link to="/apps/$app/users/$user" params={{ app, user: u.userId }} title={name} className="text-link truncate font-medium">
          {name}
        </Link>
        {sub && <span className="truncate text-xs text-muted-foreground max-sm:hidden">{sub}</span>}
        {phoneSub && <span className="truncate text-xs font-normal text-muted-foreground sm:hidden">{phoneSub}</span>}
      </span>
    </span>
  );
}

function FindUser({ value, onFind }: { value: string; onFind: (identifier: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(value);
  return (
    <form role="search" className="flex w-full items-center gap-2 sm:w-auto" onSubmit={(e) => { e.preventDefault(); onFind(text.trim()); }}>
      <InputGroup className="h-9 min-w-0 flex-1 sm:w-80">
        <InputGroupAddon>
          <Search />
        </InputGroupAddon>
        <InputGroupInput type="search" aria-label={t("users.find")} placeholder={t("users.find")} value={text} onChange={(e) => { setText(e.target.value); if (!e.target.value && value) onFind(""); }} />
      </InputGroup>
      <Button type="submit" size="sm" variant="outline">{t("common.search")}</Button>
    </form>
  );
}

export function UserState({ disabled }: { disabled: boolean }) {
  const { t } = useTranslation();
  return disabled ? <Badge variant="destructive">{t("users.disabled")}</Badge> : <Badge variant="success">{t("users.active")}</Badge>;
}

// Known is an address or number, saying when it is not verified.
export function Known({ value, verified }: { value: string; verified: boolean }) {
  const { t } = useTranslation();
  if (!value) return <span className="text-muted-foreground">—</span>;
  return (
    <span className="flex min-w-0 items-center gap-2">
      <span className="truncate" title={value}>{value}</span>
      {!verified && <Badge variant="warning">{t("users.unverified")}</Badge>}
    </span>
  );
}

const schema = z
  .object({ displayName: z.string().trim(), email: z.union([z.literal(""), z.email()]), username: z.string().trim(), phone: z.string().trim(), password: z.union([z.literal(""), password]), verified: z.boolean() })
  .refine((v) => v.email || v.username || v.phone, { path: ["email"], error: () => i18next.t("users.oneOf") })
  .refine((v) => v.password || v.email || v.phone, { path: ["password"], error: () => i18next.t("users.needsPassword") });

const blank = { displayName: "", email: "", username: "", phone: "", password: "", verified: true };

function CreateUser({ app }: { app: string }) {
  const { t } = useTranslation();
  const navigate = page.useNavigate();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: blank });
  return (
    <FormDialog
      form={form}
      trigger={<Button><UserPlus />{t("users.create")}</Button>}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(blank);
        setOpen(next);
      }}
      title={t("users.create")}
      description={t("users.createHint")}
      submitLabel={t("common.create")}
      done={t("common.done")}
      onSubmit={async ({ verified, ...v }) => {
        const u = await api.post<User>(appPath(app, "/users"), { ...v, emailVerified: verified && !!v.email, phoneVerified: verified && !!v.phone });
        void navigate({ to: "/apps/$app/users/$user", params: { app, user: u.userId } });
      }}
    >
      <FormField control={form.control} name="displayName" label={t("users.displayName")}>
        {(field) => <Input {...field} autoComplete="off" />}
      </FormField>
      <FormField control={form.control} name="email" label={t("users.email")}>
        {(field) => <Input {...field} type="email" autoComplete="off" />}
      </FormField>
      <div className="grid gap-5 sm:grid-cols-2">
        <FormField control={form.control} name="username" label={t("users.username")}>
          {(field) => <Input {...field} autoComplete="off" />}
        </FormField>
        <FormField control={form.control} name="phone" label={t("users.phone")}>
          {(field) => <Input {...field} type="tel" autoComplete="off" placeholder="+8613800138000" />}
        </FormField>
      </div>
      <FormField control={form.control} name="password" label={t("users.password")} description={t("users.passwordHint")}>
        {(field) => <Input {...field} type="password" autoComplete="new-password" />}
      </FormField>
      <FormField control={form.control} name="verified">
        {({ value, onChange, id }) => (
          <Field orientation="horizontal">
            <Switch id={id} checked={value} onCheckedChange={onChange} />
            <FieldLabel htmlFor={id}>{t("users.verified")}</FieldLabel>
          </Field>
        )}
      </FormField>
    </FormDialog>
  );
}
