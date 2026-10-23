-- Controle de Averbação: o faturamento de cada unidade por dia (das notas
-- fiscais de saída do relatório do ERP) conferido com o que foi averbado no
-- seguro de transporte, com as ocorrências que explicam as diferenças.

-- Nota fiscal de saída de uma unidade (cabeçalho). chave: a chave de acesso;
-- sem ela, "empresa-série-número". Cada importação substitui a nota inteira.
CREATE TABLE notas (
    id            INTEGER PRIMARY KEY,
    chave         TEXT    NOT NULL UNIQUE,
    empresa       INTEGER NOT NULL,
    unidade       TEXT    NOT NULL,
    serie         TEXT    NOT NULL DEFAULT '',
    numero        TEXT    NOT NULL DEFAULT '',
    emissao       TEXT    NOT NULL,
    situacao      TEXT    NOT NULL DEFAULT '',
    uf            TEXT    NOT NULL DEFAULT '',
    destinatario  TEXT    NOT NULL DEFAULT '',
    importacao_id INTEGER
);
CREATE INDEX notas_dia ON notas (unidade, emissao);

-- Itens da nota (uma linha do relatório): a categoria decide se entra no
-- faturamento a averbar.
CREATE TABLE itens (
    nota_id    INTEGER NOT NULL REFERENCES notas (id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    categoria  INTEGER,
    operacao   TEXT    NOT NULL DEFAULT '',
    cfop       TEXT    NOT NULL DEFAULT '',
    produto    TEXT    NOT NULL DEFAULT '',
    descricao  TEXT    NOT NULL DEFAULT '',
    quantidade REAL,
    medida     TEXT    NOT NULL DEFAULT '',
    valor      REAL    NOT NULL DEFAULT 0,
    PRIMARY KEY (nota_id, seq)
);

-- O que foi averbado no dia (e o casco, só informativo) por unidade.
CREATE TABLE dias (
    unidade        TEXT    NOT NULL,
    data           TEXT    NOT NULL,
    averbado       REAL,
    casco          REAL,
    versao         INTEGER NOT NULL DEFAULT 1,
    atualizado_em  TEXT    NOT NULL,
    atualizado_por TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (unidade, data)
);

-- Ocorrência que explica a diferença do dia: a(s) nota(s), o valor, o
-- motivo e quando foi averbada.
CREATE TABLE ocorrencias (
    id             INTEGER PRIMARY KEY,
    unidade        TEXT    NOT NULL,
    data           TEXT    NOT NULL,
    mercado        TEXT    NOT NULL DEFAULT '' CHECK (mercado IN ('', 'MI', 'ME')),
    notas          TEXT    NOT NULL DEFAULT '',
    valor          REAL,
    motivo         TEXT    NOT NULL DEFAULT '',
    data_averbacao TEXT,
    versao         INTEGER NOT NULL DEFAULT 1,
    criado_em      TEXT    NOT NULL,
    atualizado_em  TEXT    NOT NULL,
    atualizado_por TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX ocorrencias_dia ON ocorrencias (unidade, data);

-- Cada importação do relatório.
CREATE TABLE importacoes (
    id                INTEGER PRIMARY KEY,
    em                TEXT    NOT NULL,
    usuario           TEXT    NOT NULL,
    arquivo           TEXT    NOT NULL DEFAULT '',
    notas_novas       INTEGER NOT NULL DEFAULT 0,
    notas_atualizadas INTEGER NOT NULL DEFAULT 0,
    de                TEXT,
    ate               TEXT
);

-- Histórico de cada alteração (quem, quando, antes e depois).
CREATE TABLE historico (
    id      INTEGER PRIMARY KEY,
    em      TEXT    NOT NULL,
    usuario TEXT    NOT NULL,
    unidade TEXT    NOT NULL DEFAULT '',
    data    TEXT    NOT NULL DEFAULT '',
    campo   TEXT    NOT NULL,
    antes   TEXT    NOT NULL DEFAULT '',
    depois  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX historico_dia ON historico (unidade, data, id);
