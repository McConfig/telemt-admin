FROM node:26-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/McConfig/telemt-admin/internal/version.Version=${VERSION}" -o /out/tgadmin ./cmd/tgadmin \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/telemt-restart ./cmd/telemt-restart \
 && mkdir -p /out/run/telemt-restart && touch /out/run/telemt-restart/.keep

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/tgadmin /tgadmin
COPY --from=build /out/telemt-restart /telemt-restart
COPY --from=build --chown=65532:65532 /out/run/telemt-restart /run/telemt-restart
USER nonroot:nonroot
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/tgadmin", "healthcheck"]
ENTRYPOINT ["/tgadmin"]
CMD ["serve"]
