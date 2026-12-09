#!/bin/sh
# Atalho para administrar pelo "fly ssh console": roda o aslam como o
# usuário aslam, para que o banco e o WAL nunca fiquem com dono root.
#   fly ssh console --pty -C "aslam usuario criar -login admin -nome Administrador -perfil admin"
: "${ASLAM_DB:=/data/aslam.db}"
: "${ASLAM_WMS_DB:=/data/wms.db}"
: "${ASLAM_FISCAL_DB:=/data/fiscal.db}"
: "${ASLAM_ESCOLTAS_DB:=/data/escoltas.db}"
: "${ASLAM_CLIENTES_DB:=/data/clientes.db}"
: "${ASLAM_RASTREIO_DB:=/data/rastreio.db}"
: "${ASLAM_ORCAMENTO_DB:=/data/orcamento.db}"
export ASLAM_DB ASLAM_WMS_DB ASLAM_FISCAL_DB ASLAM_ESCOLTAS_DB ASLAM_CLIENTES_DB ASLAM_RASTREIO_DB ASLAM_ORCAMENTO_DB
if [ "$(id -u)" = 0 ]; then
    exec su-exec aslam /app/aslam "$@"
fi
exec /app/aslam "$@"
