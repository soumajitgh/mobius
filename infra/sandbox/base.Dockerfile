FROM node:24.15.0-bookworm-slim@sha256:4e6b70dd6cbfc88c8157ba19aa3d9f9cce6ba4703576d55459e45efcbc9c5f5d AS node

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS runner
WORKDIR /src/server
ENV GOTOOLCHAIN=local
COPY server/go.mod server/go.sum ./
COPY server/cmd/runner ./cmd/runner
COPY server/runner ./runner
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -mod=readonly -trimpath -o /runner ./cmd/runner

FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391
RUN apt-get update \
    && apt-get install -y --no-install-recommends bash ca-certificates curl git iproute2 libstdc++6 python3 \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 mobius \
    && useradd --uid 10001 --gid 10001 --create-home --shell /bin/bash mobius \
    && install -d -o mobius -g mobius /workspace /run/mobius \
    && install -d /opt/mobius

COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules/npm /usr/local/lib/node_modules/npm
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx

COPY --from=runner --chmod=0555 /runner /opt/mobius/runner

ENV HOME=/home/mobius
WORKDIR /workspace
USER 10001:10001
CMD ["/opt/mobius/runner"]
