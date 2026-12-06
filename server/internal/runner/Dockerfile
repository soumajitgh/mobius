FROM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS build
WORKDIR /src/server
ENV GOTOOLCHAIN=local
COPY server/go.mod server/go.sum ./
COPY server/cmd/runner ./cmd/runner
COPY server/internal/runner ./internal/runner
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /mobius-runner ./cmd/runner

FROM ghcr.io/anomalyco/opencode:2.4.5@sha256:43f16071bfdb76c734c30d9b93d56cbfd6702846f821ac28ada5d2dc386ba15a
COPY --from=build /mobius-runner /mobius-runner
COPY --from=build /src/server/internal/runner/licenses/ /usr/share/licenses/mobius/
WORKDIR /workspace
USER 65532:65532
EXPOSE 8081
HEALTHCHECK --interval=5s --timeout=3s --start-period=5s \
    CMD ["/mobius-runner", "healthcheck"]
ENTRYPOINT ["/mobius-runner"]
