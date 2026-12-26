FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=$VERSION" -o /bupt-net-auth ./cmd/bupt-net-auth && \
    touch /heartbeat

FROM scratch
ARG VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/wiederholung/bupt-net-auth" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.description="Headless BUPT wired and wireless captive portal client"
COPY --from=build /bupt-net-auth /bupt-net-auth
COPY --from=build --chown=65532:65532 /heartbeat /run/bupt-net-auth/heartbeat
COPY LICENSE /LICENSE
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/bupt-net-auth", "healthcheck"]
ENTRYPOINT ["/bupt-net-auth"]
