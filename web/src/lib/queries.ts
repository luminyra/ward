import type { Cursor } from "@luminyra/console/data-table/data-table";
import { tintAt, tintOf } from "@luminyra/console/lib/avatar";
import { infiniteQueryOptions, queryOptions, useInfiniteQuery, useQuery } from "@tanstack/react-query";

import { api, type App, appPath, enc, type Event, type Machine, type Member, type Organization, type User } from "@/lib/api";
import { qk } from "@/lib/query-keys";

export const appsQuery = queryOptions({
  queryKey: qk.apps(),
  queryFn: () => api.get<{ apps: App[] }>("/v1/apps").then((r) => r.apps ?? []),
});

// useApp is one of the apps, by its ID.
export function useApp(id: string): App | undefined {
  return useQuery(appsQuery).data?.find((a) => a.appId === id);
}

// useAppTint is the tint of an app everywhere in the console: apps take the
// tints in the order they were created, so that the first eight all differ
// and a new one changes none of the others.
export function useAppTint(id: string): string {
  const apps = useQuery(appsQuery).data ?? [];
  const place = [...apps].sort((a, b) => a.createTime.localeCompare(b.createTime) || a.appId.localeCompare(b.appId)).findIndex((a) => a.appId === id);
  return place < 0 ? tintOf(id) : tintAt(place);
}

// ward's lists come in pages, each with the token of the next.
function pages<T>(key: readonly unknown[], path: string, name: string, app?: string, query?: Record<string, string>) {
  return infiniteQueryOptions({
    queryKey: key,
    queryFn: async ({ pageParam }) => {
      const r = await api.get<Record<string, unknown>>(path, { ...query, pageSize: 20, pageToken: pageParam }, app);
      return { items: (r[name] ?? []) as T[], next: String(r.nextPageToken ?? "") };
    },
    initialPageParam: "",
    getNextPageParam: (last) => last.next || undefined,
  });
}

export const usersQuery = (app: string, identifier = "") => pages<User>(qk.users(app, identifier), appPath(app, "/users"), "users", undefined, { identifier });
export const userEventsQuery = (app: string, user: string) => pages<Event>(qk.userEvents(app, user), appPath(app, `/users/${enc(user)}/events`), "events");
export const organizationsQuery = (app: string) => pages<Organization>(qk.organizations(app), "/v1/organizations", "organizations", app);
export const membersQuery = (app: string, id: string) => pages<Member>(qk.members(app, id), `/v1/organizations/${enc(id)}/members`, "members", app);
export const machinesQuery = (app: string, ownerUserId = "") => pages<Machine>(qk.machines(app, ownerUserId), "/v1/machines", "machines", app, { ownerUserId });
export const machineEventsQuery = (app: string, id: string) => pages<Event>(qk.machineEvents(app, id), `/v1/machines/${enc(id)}/events`, "events", app);

export const userQuery = (app: string, id: string) =>
  queryOptions({ queryKey: qk.user(app, id), queryFn: () => api.get<User>(appPath(app, `/users/${enc(id)}`)), enabled: id !== "" });

export const organizationQuery = (app: string, id: string) =>
  queryOptions({ queryKey: qk.organization(app, id), queryFn: () => api.get<Organization>(`/v1/organizations/${enc(id)}`, undefined, app), enabled: id !== "" });

export const machineQuery = (app: string, id: string) =>
  queryOptions({ queryKey: qk.machine(app, id), queryFn: () => api.get<Machine>(`/v1/machines/${enc(id)}`, undefined, app), enabled: id !== "" });

// usePages reads such a list as a table's cursor.
export function usePages<T>(options: ReturnType<typeof pages<T>>): { cursor: Cursor<T>; error: Error | null; loading: boolean } {
  const q = useInfiniteQuery(options);
  return {
    cursor: { pages: q.data?.pages.map((p) => p.items) ?? [], hasMore: q.hasNextPage, loading: q.isFetching, load: () => q.fetchNextPage() },
    error: q.error,
    loading: q.isPending,
  };
}

// myEventsQuery is what happened to the account signed in, newest first.
export const myEventsQuery = queryOptions({ queryKey: qk.myEvents(), queryFn: () => api.get<{ events: Event[] }>("/v1/me/events", { pageSize: 20 }).then((r) => r.events ?? []) });
