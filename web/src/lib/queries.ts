import type { Cursor } from "@luminyra/console/data-table/data-table";
import { infiniteQueryOptions, type QueryClient, queryOptions, useInfiniteQuery, useQuery } from "@tanstack/react-query";

import { type Access, api, type App, type AppEvent, appPath, enc, type Event, type Machine, me, type Member, type Organization, type User } from "@/lib/api";
import { qk } from "@/lib/query-keys";

export const appsQuery = queryOptions({
  queryKey: qk.apps(),
  queryFn: () => api.get<{ apps: App[] }>("/v1/apps").then((r) => r.apps ?? []),
});

// signedIn asks ward who signed in. Whoever may list ward's apps is an operator:
// ward decides at each call, and refuses this one to anybody else.
export async function signedIn(client: QueryClient): Promise<User> {
  const who = await me();
  await client.fetchQuery(appsQuery);
  return who;
}

// useApp is one of the apps, by its ID.
export function useApp(id: string): App | undefined {
  return useQuery(appsQuery).data?.find((a) => a.appId === id);
}

// markOf is how an app is drawn everywhere in the console, for AppMark.
export const markOf = (a: App) => ({ id: a.appId, name: a.name, icon: a.iconUrl });

// appEventsQuery is what operators did to the app of late, newest first: enough
// that its icon and its keys do not crowd each other out.
export const appEventsQuery = (app: string) => queryOptions({ queryKey: qk.appEvents(app), queryFn: () => api.get<{ events: AppEvent[] }>(appPath(app, "/events"), { pageSize: 50 }).then((r) => r.events ?? []) });

// The first of each app's machines, for a glance at them; next says that there
// are more.
export const firstMachinesQuery = (app: string) =>
  queryOptions({
    queryKey: [...qk.machines(app), "first"],
    queryFn: () => api.get<{ machines: Machine[]; nextPageToken?: string }>("/v1/machines", { pageSize: 100 }, app).then((r) => ({ items: r.machines ?? [], next: r.nextPageToken ?? "" })),
  });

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

export const accessQuery = (app: string, user: string) => queryOptions({ queryKey: qk.access(app, user), queryFn: () => api.get<Access>(`/v1/users/${enc(user)}/access`, undefined, app) });

// A few of what one user has, for a glance at them: the machines they own, and
// what happened to their account last.
const few = 5;
export const ownedMachinesQuery = (app: string, user: string) =>
  queryOptions({
    queryKey: [...qk.machines(app, user), "few"],
    queryFn: () => api.get<{ machines?: Machine[]; nextPageToken?: string }>("/v1/machines", { ownerUserId: user, pageSize: few }, app).then((r) => ({ items: r.machines ?? [], more: !!r.nextPageToken })),
  });
export const latestUserEventsQuery = (app: string, user: string) =>
  queryOptions({ queryKey: [...qk.userEvents(app, user), "latest"], queryFn: () => api.get<{ events?: Event[] }>(appPath(app, `/users/${enc(user)}/events`), { pageSize: few }).then((r) => r.events ?? []) });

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
