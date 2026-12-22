import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ErrorAlert } from "@/components/error-alert";
import { Skeleton } from "@/components/ui/skeleton";
import { type Session, SessionContext } from "@/context/session";
import { Login } from "@/features/auth/login";
import { NoAccess } from "@/features/auth/no-access";
import { ApiError, config as loadConfig, me as whoami } from "@/lib/api";
import { outlivesSession } from "@/lib/cache";
import { appsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { callback, finish, forgetWard, signedIn, signIn, signOutURL } from "@/lib/ward";
import { router } from "@/router";

// expire ends a session that ward no longer accepts; App sets it while
// someone is signed in.
let expire: (() => void) | null = null;

// expireSession signs out locally after a request was refused with 401.
// It does nothing while no one is signed in.
export function expireSession() {
  const end = expire;
  expire = null;
  end?.();
}

// The query ward sent the browser back with, read once as the page loads.
const returned = callback();

// App reads config.json, finishes a sign-in at ward, asks ward who that is
// and shows the console to an operator, or the sign-in page. Whoever may
// list ward's apps is an operator: ward decides at each call.
export function App() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const config = useQuery({ queryKey: qk.config(), queryFn: loadConfig, staleTime: Infinity, retry: false });
  const [session, setSession] = useState(() => (!returned && signedIn() ? "kept" : ""));
  const back = useQuery({
    queryKey: qk.wardCallback(),
    queryFn: async () => {
      forgetWard();
      await finish(returned!);
      return true;
    },
    enabled: !!returned,
    staleTime: Infinity,
    gcTime: Infinity,
    retry: false,
  });
  useEffect(() => {
    if (back.data) setSession("new");
  }, [back.data]);
  const me = useQuery({
    queryKey: qk.me(session),
    queryFn: async () => {
      const who = await whoami();
      await queryClient.fetchQuery(appsQuery);
      return who;
    },
    enabled: config.isSuccess && session !== "",
    staleTime: Infinity,
    retry: false,
  });
  const login = useMutation({ mutationKey: ["me", "ward"], gcTime: 0, meta: { inline: true }, mutationFn: () => signIn(config.data!) });

  const forget = () => {
    forgetWard();
    queryClient.removeQueries({ predicate: (q) => !outlivesSession(q.queryKey) });
    setSession("");
  };
  const ready = me.isSuccess;
  useEffect(() => {
    if (!ready) return;
    expire = () => {
      forget();
      toast.error(t("login.expired"));
    };
    return () => {
      expire = null;
    };
  }, [ready, queryClient, t]);

  // Signing out goes through ward, or its sign-on would let the browser
  // straight back in.
  const signOut = async () => {
    const elsewhere = await signOutURL();
    forgetWard();
    if (elsewhere) window.location.assign(elsewhere);
    else forget();
  };

  if (config.isPending || back.isLoading || (back.isSuccess && session === "" && signedIn())) return <Booting />;
  if (config.isError) return <ErrorAlert error={config.error} className="mx-auto mt-24 max-w-md" />;
  if (me.error instanceof ApiError && me.error.status === 403) return <NoAccess message={me.error.message} onSignOut={() => void signOut()} />;
  if (session === "" || me.isError) {
    const failure = login.error ?? me.error ?? back.error;
    return (
      <Login
        host={new URL(config.data.issuer).host}
        pending={login.isPending || login.isSuccess}
        error={!failure ? undefined : failure === back.error ? t("login.failed", { reason: failure.message }) : failure instanceof ApiError && failure.status === 401 ? t("login.expired") : failure.message}
        onSignIn={() => login.mutate()}
      />
    );
  }
  if (me.isPending) return <Booting />;
  const value: Session = { config: config.data, me: me.data, signOut: () => void signOut() };
  return (
    <SessionContext value={value}>
      <RouterProvider router={router} context={{ session: value, queryClient }} />
    </SessionContext>
  );
}

// Booting stands in for the shell while the configuration and a saved
// session are checked.
function Booting() {
  const { t } = useTranslation();
  return (
    <div className="min-h-svh md:grid md:grid-cols-[16rem_1fr]" role="status" aria-label={t("common.loading")}>
      <div className="hidden flex-col gap-3 border-r bg-sidebar px-4 py-5 md:flex">
        <Skeleton className="mb-3 h-7 w-24" />
        {Array.from({ length: 8 }, (_, i) => (
          <Skeleton key={i} className="h-5 w-36" />
        ))}
      </div>
      <div className="mx-auto w-full max-w-6xl px-4 py-16 sm:px-8">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="mt-2 h-4 w-80 max-w-full" />
        <div className="mt-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
          {Array.from({ length: 4 }, (_, i) => (
            <Skeleton key={i} className="h-24" />
          ))}
        </div>
        <Skeleton className="mt-4 h-56" />
      </div>
    </div>
  );
}
