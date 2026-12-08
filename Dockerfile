FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY client ./client
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/flagpole ./cmd/flagpole

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/flagpole /usr/local/bin/flagpole
USER nonroot:nonroot
WORKDIR /data
EXPOSE 8753
ENTRYPOINT ["/usr/local/bin/flagpole"]
CMD ["serve", "-demo", "-addr", "0.0.0.0:8753", "-listen-any", "-read-only"]
