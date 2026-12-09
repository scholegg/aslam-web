-- Orçamento de Logística MI: cada revisão (ex.: "RV maio" de 2026) guarda
-- as suas premissas. O resultado das 7 contas é calculado pelo sistema a
-- partir delas; ao fechar, os valores ficam congelados em "resultado".
CREATE TABLE revisoes (
    id            INTEGER PRIMARY KEY,
    ano           INTEGER NOT NULL CHECK (ano BETWEEN 2000 AND 2100),
    nome          TEXT    NOT NULL,
    -- Meses 1..mes_corte são realizados (vêm da aba Realizado); os demais
    -- são calculados.
    mes_corte     INTEGER NOT NULL DEFAULT 0 CHECK (mes_corte BETWEEN 0 AND 11),
    status        TEXT    NOT NULL DEFAULT 'rascunho' CHECK (status IN ('rascunho', 'fechada')),
    observacao    TEXT    NOT NULL DEFAULT '',
    origem        TEXT    NOT NULL DEFAULT '', -- "copiada de RV abril/2026"
    resultado     TEXT,                        -- JSON das contas, congelado ao fechar
    versao        INTEGER NOT NULL DEFAULT 1,
    criada_em     TEXT    NOT NULL,
    criada_por    TEXT    NOT NULL DEFAULT '',
    fechada_em    TEXT,
    fechada_por   TEXT    NOT NULL DEFAULT '',
    atualizada_em TEXT    NOT NULL
);
CREATE UNIQUE INDEX revisoes_nome ON revisoes (ano, nome);

-- Premissas numéricas: grupo (prod, transf, par, tar, mix, fc, verba, ant,
-- real), unidade (código da empresa, tabela de frete ou vazio), item e mês
-- (0 quando não é mensal). Célula vazia = linha ausente.
CREATE TABLE valores (
    revisao_id INTEGER NOT NULL REFERENCES revisoes (id) ON DELETE CASCADE,
    grupo      TEXT    NOT NULL,
    unidade    TEXT    NOT NULL DEFAULT '',
    item       TEXT    NOT NULL,
    mes        INTEGER NOT NULL DEFAULT 0 CHECK (mes BETWEEN 0 AND 12),
    valor      REAL    NOT NULL,
    PRIMARY KEY (revisao_id, grupo, unidade, item, mes)
) WITHOUT ROWID;

-- Premissas de texto (destino de referência da tarifa, nome da faixa).
CREATE TABLE textos (
    revisao_id INTEGER NOT NULL REFERENCES revisoes (id) ON DELETE CASCADE,
    grupo      TEXT    NOT NULL,
    unidade    TEXT    NOT NULL DEFAULT '',
    item       TEXT    NOT NULL,
    texto      TEXT    NOT NULL,
    PRIMARY KEY (revisao_id, grupo, unidade, item)
) WITHOUT ROWID;

-- Histórico: cada célula alterada e cada ação na revisão (quem, quando,
-- antes e depois). A revisão excluída deixa o histórico (revisao_id nulo,
-- com o nome em "revisao").
CREATE TABLE historico (
    id         INTEGER PRIMARY KEY,
    revisao_id INTEGER REFERENCES revisoes (id) ON DELETE SET NULL,
    revisao    TEXT    NOT NULL DEFAULT '',
    em         TEXT    NOT NULL,
    usuario    TEXT    NOT NULL,
    acao       TEXT    NOT NULL,
    onde       TEXT    NOT NULL DEFAULT '',
    antes      TEXT    NOT NULL DEFAULT '',
    depois     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX historico_revisao ON historico (revisao_id, id);
