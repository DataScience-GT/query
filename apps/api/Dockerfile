# The query backend as a Cloud Run image: build context is apps/api.
#
#   docker build -t query-backend apps/api
#   docker run --rm -p 8080:8080 -e DATABASE_URL=... query-backend
#
# Both base images are pinned by digest. Dependabot moves the tag and digest
# together. GOTOOLCHAIN=local makes the build fail, rather than fetch a newer
# toolchain, when go.mod asks for one the golang image does not have yet.

FROM golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
WORKDIR /src

# Modules first, so a change to the code does not download them again.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# queryctl rides along so the same image can run `migrate up` as a Cloud Run job.
# BuildKit keeps the Go build cache out of the image layer (shrinking remote
# layer exports) and lets CI inject/extract it across runs.
RUN --mount=type=cache,id=query-go-build,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/server ./cmd/queryctl

# static has CA certificates and zoneinfo, and nothing else: no shell, and the
# nonroot tag runs as uid 65532.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/server /out/queryctl /
# Cloud Run sets PORT, and the server's default is the same.
EXPOSE 8080
ENTRYPOINT ["/server"]
