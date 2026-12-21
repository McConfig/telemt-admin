FROM node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.27-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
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
