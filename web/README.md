# ward console

The web console of [ward](../README.md): a single-page application that calls ward's admin API as a user who signed in at ward. It is a static site, built and deployed apart from ward.

It manages every app: its users, organizations, machines, sign-in, identity providers, emails, webhooks, secret keys and settings. **My account** changes the operator's own password, two-factor authentication and sessions.

## Build

Node.js 24 and pnpm 12:

```sh
pnpm install --frozen-lockfile
pnpm build          # dist/
pnpm lint && pnpm types:check && pnpm test
```

For live reloading against a running ward, `WARD_SERVER=http://127.0.0.1:8080 pnpm dev` serves the console and proxies `/v1/` to ward. It needs a `public/config.json`, which git ignores, with `"server": "/"`, and the dev server's address registered as [below](#configure).

## Code

The console and ward's login page share the [console look](https://github.com/luminyra/theme#console-look), which here is `console.css` of [@luminyra/theme](https://github.com/luminyra/theme). Its shell, tables, forms, dialogs and overview parts, and signing in at ward, are [@luminyra/console](https://github.com/luminyra/theme/tree/main/console), which Luminyra's consoles share. Those parts are not in this repository: a change to one is made there, and `package.json` names the commit it comes from. `src/components` holds what only this console has. They are [shadcn/ui](https://ui.shadcn.com) on [Base UI](https://base-ui.com) in a [TailAdmin](https://tailadmin.com)-like layout, blue as the brand color (others can be picked), [TanStack](https://tanstack.com) Router, Query and Table, [react-hook-form](https://react-hook-form.com) with [zod](https://zod.dev), [i18next](https://www.i18next.com) and [Motion](https://motion.dev). Text is in `src/locales/en.json` and `zh.json`, set in IBM Plex Sans, bundled from [Fontsource](https://fontsource.org).

`pnpm look` serves the console over made-up data, with ward's real login pages in front of it, so it needs Go; no ward has to run. `pnpm test:browser` opens every page and every step of signing in that way, in both languages and schemes and at three widths, and checks them with axe and by the keyboard; run `pnpm exec playwright install chromium` once before.

`src/features` holds a folder per page, `src/components` the parts pages share, and `src/lib` the API client, signing in, the queries and the logic that `pnpm test` covers.

## In bridge

[bridge](https://github.com/luminyra/bridge), the console of all services, shows these pages too. It installs this directory from git as `ward-console` and imports `ward-console/embed` (`src/embed.tsx`): the whole console without its frame, a card for its first page, and what ward knows of one user (`src/features/embed`). bridge signs the operator in and picks the app. [Embedding a console](https://github.com/luminyra/theme/blob/main/console/README.md#embedding-a-console) says how the two fit together. `src/app.tsx` and `src/main.tsx` are of the console that stands alone. For bridge's preview, which has no Go, `look/mock.ts` exports the admin API and what ward tells anyone of its apps.

## Configure

`config.json`, beside `index.html`, names ward and the console's app:

```json
{ "issuer": "https://auth.example.com", "client_id": "77617264-0000-8000-8000-636f6e736f6c" }
```

- `issuer` is ward's `issuer`, where operators sign in.
- `client_id` is the ID of the console's app: the one above, the same in every ward, unless ward's `console.app` names another.
- `server`, optional, is where ward's API is when that is not the issuer: another address, or `/` for the console's own origin behind one reverse proxy, such as when the issuer's public address does not serve the admin API.
- `look_domain`, optional, is the domain above ward and the consoles of a deployment, such as `example.com`, and the same in all of them and in ward's configuration. What is picked in one console, the language, the theme color and the light or dark scheme, and the language or the scheme picked on ward's login page, are then [those of all](https://github.com/luminyra/theme/tree/main/console#one-look-in-all-of-a-deployments-consoles). Without it each console keeps its own.

On ward's side, `ward bootstrap` makes the app and its first operator, and prints this file: see [The first administrator](../README.md#the-first-administrator). An app of your own needs:

- the console's address, such as `https://console.example.com/`, as a redirect URI and a post-logout redirect URI;
- the console's origin among its allowed origins;
- a user with the role `ward.admin` in it.

The console has no sign-in form: without a session it goes straight to ward's login page, and comes back to the page that was asked for. A page of its own shows only when that failed. It is an OpenID Connect public client: the authorization code flow with PKCE (`S256`), `state` and `nonce` (`src/lib/ward.ts` sets it up; the flow is `lib/ward` and `lib/oidc` of `@luminyra/console`). The tokens stay in the tab's sessionStorage, the access token is renewed a minute before it expires, and signing out goes through ward's logout. The language and the scheme go to ward with a sign-in, and what was picked there comes back with it. Requests about an app's roles, organizations and machines name it in `X-Ward-For-App`.

## Deploy

Upload `dist/` and a `config.json` to any static host or CDN, or run the nginx image:

```sh
docker build -t ward-console .
docker run -p 8083:80 -e WARD_ISSUER=https://auth.example.com ward-console
```

The image writes `config.json` from `WARD_ISSUER` and the optional `WARD_CONSOLE_APP`, `WARD_SERVER` and `LOOK_DOMAIN` at start and serves the console with the headers below. On another host, set them yourself:

- `Content-Security-Policy: default-src 'self'; img-src 'self' data: https://images.luminyra.dev https://auth.example.com; style-src 'self'; script-src 'self'; connect-src 'self' https://auth.example.com; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`, with ward's origin in `img-src`, for the icons of apps, and it and the server's, if that is another, in `connect-src`;
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`;
- `Cache-Control: no-cache` for `index.html`, `no-store` for `config.json`, and a long immutable lifetime for `assets/`, whose names carry their content hash.

Serve it over HTTPS: the access token travels in every request's `Authorization` header.
