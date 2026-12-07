FROM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS build
WORKDIR /src/server
ENV GOTOOLCHAIN=local
COPY server/go.mod server/go.sum ./
COPY server/cmd/runner ./cmd/runner
COPY server/internal/runner ./internal/runner
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /mobius-runner ./cmd/runner

FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    git bash curl wget ca-certificates build-essential unzip tar coreutils \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 10001 --shell /bin/bash mobius \
    && install -d -o mobius -g mobius /workspace \
    && git config --system init.defaultBranch main \
    && git config --system pull.ff only
COPY --from=build /mobius-runner /mobius-runner
COPY --from=build /src/server/internal/runner/licenses/acp-go-sdk.LICENSE /usr/share/licenses/mobius/
USER mobius
WORKDIR /workspace
ENTRYPOINT ["/mobius-runner"]
CMD ["environment"]
HEALTHCHECK --interval=10s --timeout=3s CMD ["/mobius-runner","healthcheck"]
