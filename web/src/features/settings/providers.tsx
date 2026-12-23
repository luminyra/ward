import { zodResolver } from "@hookform/resolvers/zod";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { Copyable } from "@luminyra/console/facts";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { PageHeader } from "@luminyra/console/page-header";
import { RowMenu } from "@luminyra/console/row-menu";
import { Section } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Switch } from "@luminyra/console/ui/switch";
import { Textarea } from "@luminyra/console/ui/textarea";
import { getRouteApi } from "@tanstack/react-router";
import i18next from "i18next";
import { Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { WayIcon } from "@/components/icons";
import { useSession } from "@/context/session";
import { api, appPath, type IdentityProvider } from "@/lib/api";
import { useConsoleWays } from "@/lib/console-ways";
import { type Kind, presets, providerRequest, valuesOf } from "@/lib/provider";
import { useApp } from "@/lib/queries";
import { required } from "@/lib/schemas";

const page = getRouteApi("/apps/$app/providers");

// Providers are where else an app's users may sign in: Google, Apple,
// WeChat or any OpenID Provider.
export function Providers() {
  const { t } = useTranslation();
  const { config } = useSession();
  const app = useApp(page.useParams().app);
  const [editing, setEditing] = useState<IdentityProvider | "new" | null>(null);
  const warn = useConsoleWays();
  if (!app) return null;
  const col = columns<IdentityProvider>();
  const cols = col.columns([
    col.accessor("name", {
      header: t("common.name"),
      cell: ({ row: { original: p } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <WayIcon way={{ kind: "provider", name: p.name }} />
          <span className="flex min-w-0 flex-col">
            <span className="font-medium">{p.name}</span>
            <span className="text-xs text-muted-foreground">
              {t(`providers.kindsShort.${valuesOf(p).kind}`)} <code className="font-mono">{p.id}</code>
            </span>
          </span>
        </span>
      ),
    }),
    col.accessor("issuer", { header: t("providers.issuer"), meta: { className: "w-[36%] max-w-0 max-sm:hidden" }, cell: ({ row: { original: p } }) => <span className="break-all text-muted-foreground">{p.kind === "wechat" ? t("providers.kinds.wechat") : p.issuer}</span> }),
    col.accessor("clientId", { header: t("providers.clientId"), meta: { className: "w-[36%] max-w-0 @max-[52rem]/table:hidden" }, cell: ({ row: { original: p } }) => <span className="font-mono text-xs break-all text-muted-foreground">{p.clientId || [p.wechat?.openAppId, p.wechat?.mpAppId].filter(Boolean).join(", ")}</span> }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: p } }) => <RowMenu name={p.name} onEdit={() => setEditing(p)} danger={{ label: t("common.remove"), icon: <Trash2 />, confirm: warn(app, { ...app, identityProviders: app.identityProviders.filter((x) => x !== p) }) ?? t("providers.removeConfirm", { name: p.name }), confirmLabel: t("common.remove"), onSelect: () => api.post(appPath(app.appId, ":removeIdentityProvider"), { providerId: p.id }) }} />,
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.providers")} description={t("providers.description")} actions={<Button onClick={() => setEditing("new")}><Plus />{t("providers.add")}</Button>} />
      <Section flush title={t("providers.list")} description={<span className="flex flex-wrap items-center gap-x-2">{t("providers.callbackHint")} <Copyable value={`${config.issuer.replace(/\/+$/, "")}/oauth2/callback`} /></span>}>
        <DataTable columns={cols} rowId={(p) => p.id} data={app.identityProviders} empty={t("providers.none")} />
      </Section>
      <Edit app={app.appId} taken={app.identityProviders.map((p) => p.id)} provider={editing} onClose={() => setEditing(null)} />
    </>
  );
}

const need = (ctx: z.RefinementCtx, path: string) => ctx.addIssue({ code: "custom", path: [path], message: i18next.t("forms.required") });

const schema = z
  .object({ kind: z.enum(["google", "apple", "oidc", "wechat"]), id: z.string().regex(/^[a-z0-9][a-z0-9-]*$/, { error: () => i18next.t("providers.idFormat") }), name: required, issuer: z.string().trim(), clientId: z.string().trim(), clientSecret: z.string().trim(), teamId: z.string().trim(), keyId: z.string().trim(), privateKey: z.string().trim(), openAppId: z.string().trim(), openSecret: z.string().trim(), mpAppId: z.string().trim(), mpSecret: z.string().trim(), signUp: z.boolean() })
  .superRefine((v, ctx) => {
    const fields: Record<Kind, (keyof typeof v)[]> = { google: ["clientId", "clientSecret"], oidc: ["issuer", "clientId", "clientSecret"], apple: ["clientId", "teamId", "keyId", "privateKey"], wechat: [...(v.openAppId || !v.mpAppId ? (["openAppId", "openSecret"] as const) : []), ...(v.mpAppId ? (["mpSecret"] as const) : [])] };
    for (const f of fields[v.kind]) if (!v[f]) need(ctx, f);
  });

function Edit({ app, taken, provider, onClose }: { app: string; taken: string[]; provider: IdentityProvider | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const adding = provider === "new";
  const form = useForm({ resolver: zodResolver(schema), defaultValues: valuesOf() });
  useResetOn(provider, (p) => p && form.reset(valuesOf(p === "new" ? undefined : p)));
  const kind = form.watch("kind");
  const pick = (k: Kind) => {
    form.setValue("kind", k);
    form.setValue("id", presets[k].id);
    form.setValue("name", presets[k].name);
    form.setValue("issuer", presets[k].issuer);
    form.clearErrors();
  };
  const secret = (name: "clientSecret" | "openSecret" | "mpSecret", label: string) => (
    <FormField control={form.control} name={name} label={label}>
      {(field) => <Input {...field} type="password" autoComplete="off" />}
    </FormField>
  );
  const text = (name: "clientId" | "teamId" | "keyId" | "openAppId" | "mpAppId", label: string) => (
    <FormField control={form.control} name={name} label={label}>
      {(field) => <Input {...field} autoComplete="off" spellCheck={false} />}
    </FormField>
  );
  return (
    <FormDialog
      form={form}
      open={provider !== null}
      onOpenChange={(open) => !open && onClose()}
      title={adding ? t("providers.add") : t("common.editTitle", { name: provider?.name ?? "" })}
      description={adding ? undefined : t("providers.secretAgain")}
      onSubmit={async (v) => {
        if (adding && taken.includes(v.id)) throw new Error(t("providers.taken", { id: v.id }));
        await api.post(appPath(app, ":setIdentityProvider"), providerRequest(v));
      }}
    >
      {adding && (
        <FormField control={form.control} name="kind" label={t("providers.kind")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={(k) => pick(k as Kind)} items={(Object.keys(presets) as Kind[]).map((k) => ({ value: k, label: t(`providers.kinds.${k}`) }))} />}
        </FormField>
      )}
      <div className="grid gap-5 sm:grid-cols-2">
        <FormField control={form.control} name="name" label={t("common.name")} description={t("providers.nameHint")}>
          {(field) => <Input {...field} />}
        </FormField>
        <FormField control={form.control} name="id" label="ID" description={t("providers.idHint")}>
          {(field) => <Input {...field} disabled={!adding} spellCheck={false} />}
        </FormField>
      </div>
      {kind === "oidc" && (
        <FormField control={form.control} name="issuer" label={t("providers.issuer")} description={t("providers.issuerHint")}>
          {(field) => <Input {...field} type="url" placeholder="https://accounts.example.com" />}
        </FormField>
      )}
      {kind !== "wechat" && text("clientId", t("providers.clientId"))}
      {(kind === "google" || kind === "oidc") && secret("clientSecret", t("providers.clientSecret"))}
      {kind === "apple" && (
        <>
          <div className="grid gap-5 sm:grid-cols-2">
            {text("teamId", t("providers.teamId"))}
            {text("keyId", t("providers.keyId"))}
          </div>
          <FormField control={form.control} name="privateKey" label={t("providers.privateKey")}>
            {(field) => <Textarea {...field} spellCheck={false} className="min-h-28 font-mono" placeholder={"-----BEGIN PRIVATE KEY-----\n…"} />}
          </FormField>
        </>
      )}
      {kind === "wechat" && (
        <>
          <div className="grid gap-5 sm:grid-cols-2">
            {text("openAppId", t("providers.openAppId"))}
            {secret("openSecret", t("providers.openSecret"))}
            {text("mpAppId", t("providers.mpAppId"))}
            {secret("mpSecret", t("providers.mpSecret"))}
          </div>
          <FormField control={form.control} name="signUp" description={t("providers.wechatSignUpHint")}>
            {({ value, onChange, id }) => (
              <Field orientation="horizontal">
                <Switch id={id} checked={value} onCheckedChange={onChange} />
                <FieldLabel htmlFor={id}>{t("providers.wechatSignUp")}</FieldLabel>
              </Field>
            )}
          </FormField>
        </>
      )}
    </FormDialog>
  );
}
