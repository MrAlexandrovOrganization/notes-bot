# check=skip=InvalidDefaultArgInFrom

# Base image versions are required build args supplied by Make/Compose.
ARG GO_VERSION
ARG ALPINE_VERSION
ARG NODE_VERSION
# Run build tools natively, including when an ARM runner builds the amd64 image.
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS gobuilder

# Keep the generator and compiler processes within the small amd64 runner's
# Docker memory limit. The finished runtime image does not inherit these settings.
ENV GOMAXPROCS=2 GOMEMLIMIT=500MiB GOFLAGS=-p=1

WORKDIR /app

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download

ARG PROTOC_GEN_GO_VERSION
ARG PROTOC_GEN_GO_GRPC_VERSION
ARG BUF_VERSION
ARG TEMPL_VERSION
# Release asset SHA-256 values for the pinned BUF_VERSION in makefiles/versions.mk.
RUN case "$(uname -m)" in \
      aarch64) checksum=a4bbbb9f299bf7f313bb997d449e262ef29f2f4e001de5d682504d772da1c154 ;; \
      x86_64) checksum=590b67b0cbde29b287e9772a71f46b569c2204e09a42c1c50dc425237a485e2a ;; \
      *) exit 1 ;; \
    esac && \
    wget -q -O /go/bin/buf "https://github.com/bufbuild/buf/releases/download/v${BUF_VERSION}/buf-Linux-$(uname -m)" && \
    printf '%s  %s\n' "$checksum" /go/bin/buf | sha256sum -c - && \
    chmod 0755 /go/bin/buf
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go install google.golang.org/protobuf/cmd/protoc-gen-go@${PROTOC_GEN_GO_VERSION} && \
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v${PROTOC_GEN_GO_GRPC_VERSION} && \
    go install github.com/a-h/templ/cmd/templ@${TEMPL_VERSION}

COPY buf.gen.yaml ./
COPY proto/ ./proto/
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    buf generate

COPY internal/ ./internal/
COPY frontends/ ./frontends/
COPY cmd/ ./cmd/

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    templ generate ./frontends/web/views


# Tailwind CLI needs Node — the standalone Bun-based binary is unreliable
# under some container runtimes (spurious "input file does not exist"
# errors). Runs in its own stage against just the generated views (which
# contain the Tailwind utility classes as literal strings) and input.css.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION} AS twbuilder

ENV NODE_OPTIONS=--max-old-space-size=384

WORKDIR /css
COPY --from=gobuilder /app/frontends/web/views ./views
COPY --from=gobuilder /app/frontends/web/webapp/static/input.css ./input.css
ARG TAILWIND_VERSION
RUN --mount=type=cache,target=/root/.npm \
    npm install --no-save @tailwindcss/cli@${TAILWIND_VERSION} && \
    ./node_modules/.bin/tailwindcss -i ./input.css -o ./output.css --minify


FROM gobuilder AS finalbuilder

COPY --from=twbuilder /css/output.css frontends/web/webapp/static/tailwind.css

ARG TARGETOS
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -ldflags="-s -w" -o /web ./cmd/web/


FROM alpine:${ALPINE_VERSION}

RUN apk add --no-cache ca-certificates wget && \
    adduser -D -u 10001 app && \
    for dir in /var/lib/notes-finance /var/lib/notes-ledger /var/lib/notes-ledger-key; do \
        mkdir -p "$dir" && chown app:app "$dir" && chmod 700 "$dir" || exit 1; \
    done

COPY --from=finalbuilder /web /web

USER app

CMD ["/web"]
