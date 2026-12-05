# syntax=docker/dockerfile:1

# The admin UI, embedded into the binary by go build.
FROM node:24-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# A static binary: the SQLite driver is pure Go, so no cgo.
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/sibot ./cmd/sibot

# CA certificates and nothing else; runs as an unprivileged user.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/sibot /sibot
USER nonroot:nonroot
ENTRYPOINT ["/sibot"]
CMD ["--help"]
