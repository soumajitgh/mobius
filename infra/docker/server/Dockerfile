FROM node:24.15.0-bookworm-slim@sha256:4e6b70dd6cbfc88c8157ba19aa3d9f9cce6ba4703576d55459e45efcbc9c5f5d AS web
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/web/package.json ./apps/web/
COPY packages/api/package.json ./packages/api/
COPY packages/eslint-config/package.json ./packages/eslint-config/
COPY packages/prettier-config/package.json ./packages/prettier-config/
COPY packages/typescript-config/package.json ./packages/typescript-config/
RUN pnpm install --frozen-lockfile --ignore-scripts --filter @mobius/web...
COPY packages ./packages
COPY apps/web ./apps/web
RUN pnpm --filter @mobius/web... build

FROM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS source
WORKDIR /src/apps/server
ENV GOTOOLCHAIN=local
RUN apk add --no-cache build-base
COPY apps/server/go.mod apps/server/go.sum ./
RUN go mod download
COPY packages/api/openapi.yaml /src/packages/api/openapi.yaml
COPY apps/server/oapi-codegen.yaml ./
COPY apps/server/cmd ./cmd
COPY apps/server/internal ./internal
COPY apps/server/migrations ./migrations
RUN go tool validate ../../packages/api/openapi.yaml \
    && go tool oapi-codegen -config oapi-codegen.yaml ../../packages/api/openapi.yaml
RUN install -d -m 0700 -o 65532 -g 65532 /mobius-runtime/mobius

# Compose uses this target. It leaves out the web dashboard, which runs from Vite.
FROM source AS development
RUN CGO_ENABLED=1 go build -mod=readonly -trimpath -o /mobius ./cmd/mobius \
    && CGO_ENABLED=1 go build -mod=readonly -trimpath -o /mobius-migrate ./cmd/migrate
COPY --from=source --chown=65532:65532 /mobius-runtime/ /var/lib/
USER 65532:65532
ENV MOBIUS_SERVER_DATA_DIR=/var/lib/mobius
EXPOSE 8080
ENTRYPOINT ["/mobius"]

FROM source AS build
COPY --from=web /src/apps/web/dist ./internal/transport/spa/dist
# Release workflows stamp the version, such as 0.1.0+beta.1. Local builds report "dev".
ARG MOBIUS_VERSION=
RUN CGO_ENABLED=1 go build -mod=readonly -trimpath -tags embedweb \
       -ldflags="-X github.com/soumajitgh/mobius/apps/server/internal/platform/buildinfo.version=${MOBIUS_VERSION} -linkmode external -extldflags -static" \
       -o /mobius ./cmd/mobius

FROM scratch
COPY --from=build /mobius /mobius
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build --chown=65532:65532 /mobius-runtime/ /var/lib/
USER 65532:65532
ENV MOBIUS_SERVER_HOST=0.0.0.0
ENV MOBIUS_SERVER_DATA_DIR=/var/lib/mobius
EXPOSE 8080
ENTRYPOINT ["/mobius"]
