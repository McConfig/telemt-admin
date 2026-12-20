FROM node:26-alpine@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5 AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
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
