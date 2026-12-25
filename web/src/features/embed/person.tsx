import type { Person as Of } from "@luminyra/console/embed";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { moreLink } from "@luminyra/console/overview";
import { List, ListItem, Section } from "@luminyra/console/section";
import { Tags } from "@luminyra/console/tags";
import { type UseQueryResult, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { EventItem } from "@/components/events";
import { MachineIcon } from "@/components/icons";
import { Standing } from "@/features/machines";
import { Known, UserState } from "@/features/users";
import { accessQuery, latestUserEventsQuery, ownedMachinesQuery, useApp, userQuery } from "@/lib/queries";

// Person is what ward knows of one user of one app, for the page about a user
// in a unified console: their account, what happened to it last, and the
// organizations and machines that are theirs. What changes the account is on
// its own page here, which this leads to.
export function Person({ app, user }: Of) {
  const { t } = useTranslation();
  const known = useApp(app);
  const { error } = useQuery(userQuery(app, user));
  if (!known) return <p className="text-sm text-muted-foreground">{t("embed.unserved", { name: "ward" })}</p>;
  if (error) return <ErrorAlert error={error} />;
  return (
    <div className="grid grid-cols-1 items-start gap-5 md:grid-cols-2 xl:grid-cols-3">
      <Account app={app} user={user} />
      <Activity app={app} user={user} />
      <div className="grid grid-cols-1 gap-5 md:max-xl:col-span-2 md:max-xl:grid-cols-2">
        <Organizations app={app} user={user} />
        <Machines app={app} user={user} />
      </div>
    </div>
  );
}

function Account({ app, user }: Of) {
  const { t } = useTranslation();
  const q = useQuery(userQuery(app, user));
  const access = useQuery(accessQuery(app, user));
  const u = q.data;
  return (
    <Section flush={!u} title={t("users.account")} action={u && <Link to="/apps/$app/users/$user" params={{ app, user }} className={moreLink}>{t("embedded.openAccount")}</Link>}>
      <Read query={q}>
        {u && (
          <Facts
            align="end"
            items={[
              [t("common.state"), <UserState key="state" disabled={u.disabled} />],
              [t("users.displayName"), u.displayName],
              [t("users.email"), u.email && <Known value={u.email} verified={u.emailVerified} />],
              [t("users.phone"), u.phone && <Known value={u.phone} verified={u.phoneVerified} />],
              [t("users.username"), u.username],
              !!access.data && [t("users.roles"), <Tags key="roles" items={access.data.roles} />],
            ]}
          />
        )}
      </Read>
    </Section>
  );
}

function Activity({ app, user }: Of) {
  const { t } = useTranslation();
  const q = useQuery(latestUserEventsQuery(app, user));
  return (
    <Section flush title={t("events.title")}>
      <Read query={q} empty={!q.data?.length && t("events.none")}>
        <List>{q.data?.map((e) => <EventItem key={`${e.time} ${e.type}`} event={e} />)}</List>
      </Read>
    </Section>
  );
}

function Organizations({ app, user }: Of) {
  const { t } = useTranslation();
  const q = useQuery(accessQuery(app, user));
  const list = q.data?.organizations ?? [];
  return (
    <Section flush title={t("nav.pages.organizations")}>
      <Read query={q} empty={!list.length && t("users.noOrganizations")}>
        <List>
          {list.map(({ organization: o, roles }) => (
            <ListItem key={o.organizationId} className="flex-wrap gap-y-1.5">
              <Link to="/apps/$app/organizations/$organization" params={{ app, organization: o.organizationId }} className="text-link font-medium">{o.name}</Link>
              <Tags items={roles} />
            </ListItem>
          ))}
        </List>
      </Read>
    </Section>
  );
}

function Machines({ app, user }: Of) {
  const { t } = useTranslation();
  const q = useQuery(ownedMachinesQuery(app, user));
  const { items = [], more = false } = q.data ?? {};
  return (
    <Section flush title={t("nav.pages.machines")} action={more && <Link to="/apps/$app/machines" params={{ app }} className={moreLink}>{t("embedded.allMachines")}</Link>}>
      <Read query={q} empty={!items.length && t("embedded.noMachines")}>
        <List>
          {items.map((m) => (
            <ListItem key={m.machineId}>
              <span className="flex min-w-0 items-center gap-3">
                <MachineIcon kind={m.kind} />
                <Link to="/apps/$app/machines/$machine" params={{ app, machine: m.machineId }} className="text-link truncate font-medium">{m.displayName}</Link>
              </span>
              <Standing machine={m} />
            </ListItem>
          ))}
        </List>
      </Read>
    </Section>
  );
}

// Read is a card's content once it was read, or why it was not.
function Read({ query, empty, children }: { query: UseQueryResult; empty?: ReactNode; children: ReactNode }) {
  if (query.error) return <ErrorAlert error={query.error} className="m-4 w-auto" />;
  if (query.isPending) return <List loading />;
  return empty ? <List empty={empty} /> : children;
}
