# syntax=docker/dockerfile:1

# Build arguments:
#   WITH_BROWSER=1 (default) installs Chromium, needed for page screenshots and
#                  for reading sites with a saved login (X, Instagram …).
#   WITH_YTDLP=1 (default) installs yt-dlp (with Deno, which it needs for
#                  YouTube) for video analysis; ffmpeg is always included.
#   WITH_TOOLS=1   installs every external tool seekr can run: Sherlock,
#                  Maigret, holehe, GHunt, theHarvester, SpiderFoot, PhoneInfoga,
#                  subfinder and Amass (ExifTool is always included). The image
#                  is then about 1.5 GB larger. The docker workflow publishes it
#                  with the tag suffix -full.

# The web interface is the same for every platform, so it is built once on the
# build machine. npm can hang under emulation.
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS="${TARGETOS:-linux}" GOARCH="${TARGETARCH:-$(go env GOARCH)}" go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /seekr ./cmd/seekr

# The Go-based tools, cross-compiled on the build machine (fast even for arm64).
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS gotools
ARG WITH_TOOLS=0
ARG TARGETOS
ARG TARGETARCH
RUN mkdir /out && if [ "$WITH_TOOLS" = "1" ]; then \
      set -e; \
      export CGO_ENABLED=0 GOFLAGS=-mod=mod GOOS="${TARGETOS:-linux}" GOARCH="${TARGETARCH:-$(go env GOARCH)}"; \
      go install -trimpath -ldflags "-s -w" github.com/projectdiscovery/subfinder/v2/cmd/subfinder@v2.17.0; \
      go install -trimpath -ldflags "-s -w" github.com/owasp-amass/amass/v4/cmd/amass@v4.2.0; \
      # PhoneInfoga embeds a web UI that seekr does not use (it runs "scan"); \
      # build it from a copy with a placeholder page. \
      src=$(go mod download -json github.com/sundowndev/phoneinfoga/v2@v2.11.0 | sed -n 's/.*"Dir": "\(.*\)".*/\1/p'); \
      cp -r "$src" /tmp/phoneinfoga && chmod -R u+w /tmp/phoneinfoga; \
      mkdir -p /tmp/phoneinfoga/web/client/dist; \
      echo '<!doctype html><title>PhoneInfoga</title>' > /tmp/phoneinfoga/web/client/dist/index.html; \
      (cd /tmp/phoneinfoga && go build -trimpath -ldflags "-s -w" -o /out/phoneinfoga .); \
      bin="$(go env GOPATH)/bin"; [ -d "$bin/${GOOS}_${GOARCH}" ] && bin="$bin/${GOOS}_${GOARCH}"; \
      cp "$bin/subfinder" "$bin/amass" /out/; \
    fi

FROM debian:trixie-slim
ARG WITH_BROWSER=1
ARG WITH_TOOLS=0
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata libimage-exiftool-perl ffmpeg \
    && useradd -m -u 1000 seekr \
    && rm -rf /var/lib/apt/lists/*
RUN if [ "$WITH_BROWSER" = "1" ]; then \
      apt-get update && apt-get install -y --no-install-recommends chromium fonts-noto-core fonts-noto-color-emoji \
      && rm -rf /var/lib/apt/lists/*; \
    fi
# yt-dlp in its own Python environment. Video sites change often: rebuild the
# image to update it when downloads start to fail.
ARG WITH_YTDLP=1
RUN if [ "$WITH_YTDLP" = "1" ]; then \
      set -e; \
      apt-get update && apt-get install -y --no-install-recommends python3 python3-venv; \
      python3 -m venv /opt/yt-dlp && /opt/yt-dlp/bin/pip install --no-cache-dir "yt-dlp[default,deno]"; \
      ln -s /opt/yt-dlp/bin/yt-dlp /usr/local/bin/yt-dlp; \
      rm -rf /var/lib/apt/lists/*; \
    fi
# The Python tools, each in its own environment managed by uv. A tool that
# fails to install is reported and left out rather than failing the build;
# seekr's External tools page shows what is installed.
ENV UV_TOOL_DIR=/opt/tools UV_TOOL_BIN_DIR=/usr/local/bin UV_PYTHON_INSTALL_DIR=/opt/python UV_NO_CACHE=1
RUN if [ "$WITH_TOOLS" = "1" ]; then \
      set -e; \
      apt-get update && apt-get install -y --no-install-recommends python3 python3-venv git; \
      python3 -m venv /opt/uv && /opt/uv/bin/pip install --no-cache-dir uv && ln -s /opt/uv/bin/uv /usr/local/bin/uv; \
      failed=""; \
      for t in sherlock-project maigret holehe ghunt; do uv tool install "$t" || failed="$failed $t"; done; \
      # theHarvester needs a newer Python than Debian has; uv downloads it. \
      uv tool install --python 3.14 git+https://github.com/laramies/theHarvester.git || failed="$failed theHarvester"; \
      # SpiderFoot is not on PyPI and pins old libraries: give it Python 3.11. \
      if git clone --depth 1 https://github.com/smicallef/spiderfoot.git /opt/spiderfoot \
         && uv venv --python 3.11 /opt/spiderfoot/.venv \
         && uv pip install --python /opt/spiderfoot/.venv/bin/python -r /opt/spiderfoot/requirements.txt; then \
        printf '#!/bin/sh\nexec /opt/spiderfoot/.venv/bin/python /opt/spiderfoot/sf.py "$@"\n' > /usr/local/bin/spiderfoot; \
        chmod 755 /usr/local/bin/spiderfoot; \
      else failed="$failed spiderfoot"; fi; \
      chmod -R a+rX /opt/tools /opt/python /opt/spiderfoot 2>/dev/null || true; \
      rm -rf /var/lib/apt/lists/* /root/.cache; \
      if [ -n "$failed" ]; then echo "WARNING: not installed:$failed" >&2; fi; \
    fi
COPY --from=gotools /out/ /usr/local/bin/
# New volumes take over the owner of these directories. Without them Docker
# would create the volumes for root, and seekr could not write to them.
RUN mkdir /data /config && chown seekr:seekr /data /config
USER seekr
ENV SEEKR_DATA_DIR=/data SEEKR_CONFIG_DIR=/config
VOLUME ["/data", "/config"]
COPY --from=build /seekr /usr/local/bin/seekr
EXPOSE 8569
# Inside a container the server must listen on all interfaces. Enable login
# (auth.enabled in /config/config.toml) before exposing the port beyond localhost.
ENTRYPOINT ["seekr"]
CMD ["serve", "--listen", "0.0.0.0:8569"]
