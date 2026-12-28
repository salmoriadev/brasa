# The binary is built outside, so this needs no base image:
#   CGO_ENABLED=0 GOOS=linux go build -trimpath -o dist/collector ./cmd/collector
#   docker build -f cmd/collector/Dockerfile -t brasa-collector:0.1.0 dist
# There are no CA certificates here. A sink that uses TLS will need them.
FROM scratch
COPY collector /collector
USER 65532:65532
ENTRYPOINT ["/collector"]
