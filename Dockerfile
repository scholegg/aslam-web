# syntax=docker/dockerfile:1.7
# Imagem do Aslam para o Fly.io: executável estático + Litestream (réplica
# contínua do SQLite no Tigris). O CSS gerado já está versionado, então o
# build não precisa do Tailwind.
#
# A imagem é sempre montada inteira (02/12/2026): base Alpine do dia, com
# "apk upgrade", e o Litestream compilado aqui com o Go do build. Antes, os
# deploys empilhavam o programa novo sobre a imagem anterior: os pacotes do
# sistema nunca eram atualizados e as camadas chegaram a 117 (o Docker
# aceita cerca de 127).

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/aslam ./cmd/aslam
# Litestream do código-fonte (módulo conferido pelo banco de somas do Go),
# como o binário oficial (Go puro), mas com o Go deste build: o da release
# 0.5.17 vinha com o Go 1.25 e dependências com falhas conhecidas.
ARG LITESTREAM_VERSION=0.5.18
RUN CGO_ENABLED=0 GOBIN=/out go install -trimpath -ldflags "-s -w -X main.Version=${LITESTREAM_VERSION}" \
    github.com/benbjohnson/litestream/cmd/litestream@v${LITESTREAM_VERSION}

FROM alpine:3.22
RUN apk upgrade --no-cache \
 && apk add --no-cache ca-certificates su-exec \
 && addgroup -S aslam && adduser -S -D -G aslam -h /data -s /sbin/nologin aslam

COPY --from=build /out/litestream /usr/local/bin/litestream
COPY --from=build /out/aslam /app/aslam
COPY --chmod=755 deploy/fly/entrypoint.sh /app/entrypoint.sh
COPY --chmod=755 deploy/fly/aslam-cli.sh /usr/local/bin/aslam
COPY deploy/fly/litestream.yml /etc/litestream.yml

EXPOSE 8080
ENTRYPOINT ["/app/entrypoint.sh"]
