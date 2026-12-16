FROM node:24.15.0-bookworm-slim@sha256:4e6b70dd6cbfc88c8157ba19aa3d9f9cce6ba4703576d55459e45efcbc9c5f5d AS web-assets
WORKDIR /src
COPY server/internal/transport/web/package.json server/internal/transport/web/package-lock.json ./
RUN npm ci
COPY server/internal/transport/web/templates ./templates
COPY server/internal/transport/web/styles/ ./styles/
RUN mkdir assets && npm run build

FROM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS build
WORKDIR /src/server
ENV GOTOOLCHAIN=local
RUN apk add --no-cache build-base
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY contract/openapi.yaml /src/contract/openapi.yaml
COPY server/oapi-codegen.yaml ./
COPY server/cmd ./cmd
COPY server/internal ./internal
COPY server/migrations ./migrations
COPY --from=web-assets /src/assets/ ./internal/transport/web/assets/
# Release workflows stamp the version, such as 0.1.0+beta.1. Local builds report "dev".
ARG MOBIUS_VERSION=
RUN go tool validate ../contract/openapi.yaml \
    && go tool oapi-codegen -config oapi-codegen.yaml ../contract/openapi.yaml \
    && go tool templ generate -path internal/transport/web/templates \
    && CGO_ENABLED=1 go build -mod=readonly -trimpath \
       -ldflags="-X github.com/soumajitgh/mobius/server/internal/platform/buildinfo.version=${MOBIUS_VERSION} -linkmode external -extldflags -static" \
       -o /mobius ./cmd/mobius
RUN install -d -m 0700 -o 65532 -g 65532 /mobius-runtime/mobius

FROM build AS development
RUN CGO_ENABLED=1 go build -mod=readonly -trimpath -o /mobius-migrate ./cmd/migrate
COPY --from=build --chown=65532:65532 /mobius-runtime/ /var/lib/
USER 65532:65532
ENV MOBIUS_DATA_DIR=/var/lib/mobius
EXPOSE 8080
ENTRYPOINT ["/mobius"]

FROM scratch
COPY --from=build /mobius /mobius
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=web-assets /src/assets/*.LICENSE /usr/share/licenses/mobius/
COPY --from=build --chown=65532:65532 /mobius-runtime/ /var/lib/
USER 65532:65532
ENV HOST=0.0.0.0
ENV MOBIUS_DATA_DIR=/var/lib/mobius
EXPOSE 8080
ENTRYPOINT ["/mobius"]
