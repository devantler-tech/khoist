# syntax=docker/dockerfile:1.7
#checkov:skip=CKV_DOCKER_2:Kubernetes probes cover each binary in this multi-entrypoint image.
# Compile on the build machine's own processor; Go targets the requested platform without emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
# Use HTTP/1.1 for dependency downloads because the hosted proxy connection can reset HTTP/2 streams.
RUN GODEBUG=http2client=0 go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/manager . && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/demo-product ./cmd/demo-product && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/http-source ./cmd/http-source && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/contract-probe ./cmd/contract-probe && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/dsp-catalog ./cmd/dsp-catalog && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/publisher-review ./cmd/publisher-review && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/product-check ./cmd/product-check && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/sql-product ./cmd/sql-product && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/composed-product ./cmd/composed-product
# Collect the license notices of every module in the binaries, plus the Go standard library's own.
RUN GODEBUG=http2client=0 go run github.com/google/go-licenses/v2@v2.0.1 save . ./cmd/demo-product ./cmd/http-source ./cmd/contract-probe \
      ./cmd/dsp-catalog ./cmd/publisher-review ./cmd/product-check ./cmd/sql-product ./cmd/composed-product \
      --ignore github.com/devantler-tech/khoist --save_path /out/licenses && \
    cp LICENSE /out/licenses/LICENSE && \
    cp "$(go env GOROOT)/LICENSE" /out/licenses/GO-LICENSE
# Fail the build when a module in any of the binaries has no notice. A notice counts for the closest module above it.
RUN find /out/licenses -type f > /tmp/notices && \
    for binary in /out/*; do \
      [ -f "$binary" ] || continue; \
      go version -m "$binary" > /tmp/modules || exit 1; \
      awk ' \
        $1 == "dep" { need[$2] } \
        /^\/out\/licenses\// { path = substr($1, 15); while (sub("/[^/]*$", "", path)) if (path in need) { have[path]; break } } \
        END { for (module in need) if (!(module in have)) { print "no license notice for " module; missing = 1 } exit missing } \
      ' /tmp/modules /tmp/notices || exit 1; \
    done

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/manager /manager
COPY --from=build /out/demo-product /demo-product
COPY --from=build /out/http-source /http-source
COPY --from=build /out/contract-probe /contract-probe
COPY --from=build /out/dsp-catalog /dsp-catalog
COPY --from=build /out/publisher-review /publisher-review
COPY --from=build /out/product-check /product-check
COPY --from=build /out/sql-product /sql-product
COPY --from=build /out/composed-product /composed-product
COPY --from=build /out/licenses /licenses
USER 65532:65532
ENTRYPOINT ["/manager"]
