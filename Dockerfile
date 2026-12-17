# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/fadewalk/drrehearsal/internal/cli.Version=${VERSION}" \
    -o /out/drrehearsal ./cmd/drrehearsal

FROM alpine:3.22
RUN apk add --no-cache ca-certificates curl \
    && adduser -D -u 10001 drr
COPY --from=build /out/drrehearsal /usr/local/bin/drrehearsal
USER drr
ENV HOME=/home/drr
WORKDIR /home/drr
ENTRYPOINT ["drrehearsal"]