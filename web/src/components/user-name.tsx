import { MemberAvatar } from "@luminyra/console/member-avatar";
import type { Option } from "@luminyra/console/select-dropdown";
import { Combobox, ComboboxContent, ComboboxEmpty, ComboboxInput, ComboboxItem, ComboboxList } from "@luminyra/console/ui/combobox";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { api, appPath, nameOf, type User } from "@/lib/api";
import { userQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

// UserName names a user known by ID, linking to their page; bare is the
// name alone.
export function UserName({ app, id, bare }: { app: string; id: string; bare?: boolean }) {
  const { data: u } = useQuery({ ...userQuery(app, id), staleTime: 60_000 });
  const name = u ? nameOf(u) : id.slice(0, 8);
  if (bare) return <Link to="/apps/$app/users/$user" params={{ app, user: id }} className="text-link">{name}</Link>;
  return (
    <span className="flex min-w-0 items-center gap-2.5">
      <MemberAvatar name={name} size="sm" />
      <span className="flex min-w-0 flex-col">
        <Link to="/apps/$app/users/$user" params={{ app, user: id }} className="text-link truncate font-medium">
          {name}
        </Link>
        {u && u.email && u.email !== name && <span className="truncate text-xs text-muted-foreground">{u.email}</span>}
      </span>
    </span>
  );
}

// UserPicker picks a user of the app. It offers the first of them, and
// finds any other by their whole email address, username or phone number,
// which is how ward looks users up.
export function UserPicker({ id, app, value, onChange, "aria-invalid": invalid }: { id?: string; app: string; value: string; onChange: (id: string) => void; "aria-invalid"?: boolean }) {
  const { t } = useTranslation();
  const [typed, setTyped] = useState("");
  const [identifier, setIdentifier] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setIdentifier(typed.trim()), 300);
    return () => clearTimeout(timer);
  }, [typed]);
  const list = (identifier: string) => ({ queryKey: [...qk.users(app, identifier), "pick"], queryFn: () => api.get<{ users: User[] }>(appPath(app, "/users"), { identifier, pageSize: 100 }).then((r) => r.users ?? []) });
  const first = useQuery(list(""));
  const found = useQuery({ ...list(identifier), enabled: identifier.length > 2 });
  const users = new Map([...(first.data ?? []), ...(found.data ?? [])].map((u) => [u.userId, u]));
  const items: Option[] = [...users.values()].map((u) => {
    const known = [u.email, u.username, u.phone].filter((x) => x && x !== nameOf(u));
    return { value: u.userId, label: known.length ? `${nameOf(u)} (${known.join(", ")})` : nameOf(u) };
  });
  return (
    <Combobox items={items} value={items.find((o) => o.value === value) ?? null} onValueChange={(o: Option | null) => onChange(o?.value ?? "")} onInputValueChange={setTyped} isItemEqualToValue={(a: Option, b: Option) => a.value === b.value} autoHighlight>
      <ComboboxInput id={id} aria-invalid={invalid} placeholder={t("users.pick")} showClear={value !== ""} className="w-full" />
      <ComboboxContent>
        <ComboboxEmpty>{found.isFetching ? t("common.loading") : t("users.pickNone")}</ComboboxEmpty>
        <ComboboxList>
          {(o: Option) => (
            <ComboboxItem key={o.value} value={o}>
              <span className="truncate">{o.label}</span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  );
}
