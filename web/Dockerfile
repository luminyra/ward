# The console as an nginx image. WARD_ISSUER is ward's issuer, where
# operators sign in. WARD_CONSOLE_APP is the ID of the app they sign in to when
# console.app in ward's configuration names one; without it, it is the app that
# `ward bootstrap` creates. WARD_SERVER names where ward's API is
# when that is elsewhere: another address, or / for the console's own origin.
# Build from this directory:
#
#	docker build -t ward-console .
#	docker run -p 8083:80 -e WARD_ISSUER=https://auth.example.com ward-console
FROM node:24-alpine AS build
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY patches ./patches
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM nginx:1.29-alpine
COPY deploy/nginx.conf.template /etc/nginx/templates/default.conf.template
COPY deploy/config.envsh /docker-entrypoint.d/10-ward-config.envsh
COPY --from=build /src/dist /usr/share/nginx/html
