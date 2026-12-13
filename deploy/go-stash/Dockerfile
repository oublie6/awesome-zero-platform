# Build the upstream executable independently of the application Go module.
FROM golang:1.25.8-alpine AS build
RUN CGO_ENABLED=0 GOBIN=/out go install github.com/kevwan/go-stash/stash@v1.2.0
FROM scratch
COPY --from=build /out/stash /stash
USER 65532:65532
ENTRYPOINT ["/stash"]
CMD ["-f", "/etc/go-stash/config.yaml"]
