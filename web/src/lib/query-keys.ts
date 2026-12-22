// qk names every query the console caches; each key starts with its own
// first segment and holds one shape of data.
export const qk = {
  config: () => ["config"] as const,
  wardCallback: () => ["ward-callback"] as const,
  me: (session: string) => ["me", session] as const,
  apps: () => ["apps"] as const,
  secretKeys: (app: string) => ["secret-keys", app] as const,
  webhooks: (app: string) => ["webhooks", app] as const,
  mail: (app: string) => ["mail", app] as const,
  users: (app: string, identifier = "") => ["users", app, identifier] as const,
  user: (app: string, user: string) => ["user", app, user] as const,
  access: (app: string, user: string) => ["access", app, user] as const,
  identities: (app: string, user: string) => ["identities", app, user] as const,
  userEvents: (app: string, user: string) => ["user-events", app, user] as const,
  organizations: (app: string) => ["organizations", app] as const,
  organization: (app: string, id: string) => ["organization", app, id] as const,
  members: (app: string, id: string) => ["members", app, id] as const,
  machines: (app: string, owner = "") => ["machines", app, owner] as const,
  machine: (app: string, id: string) => ["machine", app, id] as const,
  machineEvents: (app: string, id: string) => ["machine-events", app, id] as const,
  sessions: () => ["sessions"] as const,
  factors: () => ["factors"] as const,
};
