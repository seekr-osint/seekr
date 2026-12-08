# syntax=docker/dockerfile:1

FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.24-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /seekr ./cmd/seekr

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 1000 seekr
USER seekr
ENV SEEKR_DATA_DIR=/data SEEKR_CONFIG_DIR=/config
VOLUME ["/data", "/config"]
COPY --from=build /seekr /usr/local/bin/seekr
EXPOSE 8569
# Inside a container the server must listen on all interfaces. Enable login
# (auth.enabled in /config/config.toml) before exposing the port beyond localhost.
ENTRYPOINT ["seekr"]
CMD ["serve", "--listen", "0.0.0.0:8569"]
