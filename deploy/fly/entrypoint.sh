#!/bin/sh
# Sobe o Aslam no Fly.io. O volume chega com dono root: ajusta para o
# usuário aslam e roda tudo sem privilégios.
#
# Com o bucket do Tigris configurado (fly storage create define BUCKET_NAME),
# o Litestream restaura o banco quando o volume está vazio, sobe o Aslam como
# processo filho e replica cada gravação em segundos.
set -eu

mkdir -p /data/backups
chown -R aslam:aslam /data

if [ -n "${BUCKET_NAME:-}" ]; then
    exec su-exec aslam litestream replicate -config /etc/litestream.yml \
        -restore-if-db-not-exists -exec "/app/aslam serve"
fi

echo "AVISO: BUCKET_NAME não definido; o banco NÃO está sendo replicado (rode fly storage create)." >&2
exec su-exec aslam /app/aslam serve
