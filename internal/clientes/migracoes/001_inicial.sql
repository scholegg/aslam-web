-- Clientes de vendas do mercado interno (Administração → Clientes): cada
-- CNPJ, sem o nome, com o vendedor, o representante e o valor da descarga
-- por tonelada. Os CNPJs vêm das DANFEs importadas na tela.
CREATE TABLE clientes (
    cnpj           TEXT    PRIMARY KEY CHECK (length(cnpj) = 14),
    vendedor       TEXT    NOT NULL DEFAULT '',
    representante  TEXT    NOT NULL DEFAULT '',
    descarga_ton   REAL    CHECK (descarga_ton IS NULL OR descarga_ton >= 0),
    criado_em      TEXT    NOT NULL,
    criado_por     TEXT    NOT NULL DEFAULT '',
    atualizado_em  TEXT    NOT NULL,
    atualizado_por TEXT    NOT NULL DEFAULT ''
) WITHOUT ROWID;

-- Histórico de cada alteração (quem, quando, antes e depois).
CREATE TABLE historico (
    id      INTEGER PRIMARY KEY,
    em      TEXT    NOT NULL,
    usuario TEXT    NOT NULL,
    cnpj    TEXT    NOT NULL,
    campo   TEXT    NOT NULL,
    antes   TEXT    NOT NULL DEFAULT '',
    depois  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX historico_cnpj ON historico (cnpj, id);
