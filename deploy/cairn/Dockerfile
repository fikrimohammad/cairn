# cairn: release sync and the other scheduled jobs. Build from the repo root:
#   docker build -t cairn:<version> --build-arg VERSION=<version> -f deploy/cairn/Dockerfile .
# Both base images are pinned by digest (refresh them deliberately, never to :latest).

FROM golang:1.26.5-bookworm@sha256:53eeac89074db483fdf0ab3be1df32bf6e47562263d2d0d6baa7f26acb4957dd AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/cairn ./cmd/cairn \
 && mkdir -p /out/data/state

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/cairn /usr/local/bin/cairn
# The named volume mounted at /cairn starts as a copy of this directory, so it belongs to the non-root user.
COPY --from=build --chown=65532:65532 /out/data /cairn
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/cairn"]
CMD ["run"]
