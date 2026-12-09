# syntax=docker/dockerfile:1

FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.25-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /seekr ./cmd/seekr

FROM alpine:3.22
# ExifTool is small and always included. Chromium (about 250 MB) is needed for
# page screenshots and for reading sites with a saved login (X, Instagram …);
# build with --build-arg WITH_BROWSER=0 to leave it out. Build with
# --build-arg WITH_TOOLS=1 to also install Sherlock, Maigret, holehe and GHunt
# (about 300 MB more).
ARG WITH_BROWSER=1
ARG WITH_TOOLS=0
RUN apk add --no-cache ca-certificates tzdata exiftool && adduser -D -u 1000 seekr
RUN if [ "$WITH_BROWSER" = "1" ]; then \
      apk add --no-cache chromium font-noto font-noto-emoji; \
    fi
RUN if [ "$WITH_TOOLS" = "1" ]; then \
      apk add --no-cache python3 pipx git && \
      PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/usr/local/bin pipx install sherlock-project && \
      PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/usr/local/bin pipx install maigret && \
      PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/usr/local/bin pipx install holehe && \
      PIPX_HOME=/opt/pipx PIPX_BIN_DIR=/usr/local/bin pipx install ghunt; \
    fi
USER seekr
ENV SEEKR_DATA_DIR=/data SEEKR_CONFIG_DIR=/config
VOLUME ["/data", "/config"]
COPY --from=build /seekr /usr/local/bin/seekr
EXPOSE 8569
# Inside a container the server must listen on all interfaces. Enable login
# (auth.enabled in /config/config.toml) before exposing the port beyond localhost.
ENTRYPOINT ["seekr"]
CMD ["serve", "--listen", "0.0.0.0:8569"]
