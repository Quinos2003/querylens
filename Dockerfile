# syntax=docker/dockerfile:1

# cgo is required: pg_query_go wraps the C Postgres parser.
FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
# Optional extra CA bundle for builds behind a TLS-intercepting proxy: --secret id=extra_ca,src=bundle.pem
RUN --mount=type=secret,id=extra_ca,required=false \
    --mount=type=cache,target=/go/pkg/mod \
    if [ -s /run/secrets/extra_ca ]; then export SSL_CERT_FILE=/run/secrets/extra_ca; fi; \
    go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/querylens ./cmd/querylens && \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/querylens-index ./cmd/querylens-index

# distroless/base has glibc and CA certificates, no shell, and runs as an unprivileged user.
FROM gcr.io/distroless/base-debian12:nonroot
WORKDIR /app
COPY --from=build /out/ /app/
COPY docs/ /app/docs/
ENV QUERYLENS_TRANSPORT=http \
    QUERYLENS_HTTP_ADDR=0.0.0.0:8080 \
    QUERYLENS_DOCS_DIR=/app/docs
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/querylens"]
