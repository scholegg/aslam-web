# syntax=docker/dockerfile:1.7
# Imagem do Aslam para o Fly.io: executável estático + Litestream (réplica
# contínua do SQLite no Tigris). O CSS gerado já está versionado, então o
# build não precisa do Tailwind.

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/aslam ./cmd/aslam

FROM alpine:3.22
ARG LITESTREAM_VERSION=0.5.17
ADD --checksum=sha256:cfb371176d164437ae869f8351cfde49bd1804ae71c61923f75c9cba9c9c006d \
    https://github.com/benbjohnson/litestream/releases/download/v${LITESTREAM_VERSION}/litestream-${LITESTREAM_VERSION}-linux-x86_64.tar.gz /tmp/litestream.tgz
RUN apk add --no-cache ca-certificates su-exec \
 && tar -xzf /tmp/litestream.tgz -C /usr/local/bin litestream \
 && rm /tmp/litestream.tgz \
 && addgroup -S aslam && adduser -S -D -G aslam -h /data -s /sbin/nologin aslam

COPY --from=build /out/aslam /app/aslam
COPY --chmod=755 deploy/fly/entrypoint.sh /app/entrypoint.sh
COPY --chmod=755 deploy/fly/aslam-cli.sh /usr/local/bin/aslam
COPY deploy/fly/litestream.yml /etc/litestream.yml

EXPOSE 8080
ENTRYPOINT ["/app/entrypoint.sh"]
