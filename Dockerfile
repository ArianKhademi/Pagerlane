# Pagerlane: React app built by Node, Go BFF serving the API and the app.
FROM node:22-alpine AS web
WORKDIR /web
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.26-alpine AS api
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/ArianKhademi/Pagerlane/backend/internal/telemetry.Version=${VERSION}" -o /out/pagerlane ./cmd/pagerlane

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=api /out/pagerlane /pagerlane
COPY --from=web /web/dist /web
COPY deploy/pagerlane.yaml /etc/pagerlane/pagerlane.yaml
ENV PAGERLANE_STATIC_DIR=/web
EXPOSE 8088
USER nonroot
ENTRYPOINT ["/pagerlane", "-config", "/etc/pagerlane/pagerlane.yaml"]
