-- Controle de Escoltas (RJ): uma linha por escolta solicitada (Nº SLC), na
-- competência da aba da planilha. Viagem é a AE do painel: os documentos
-- vêm de lá; aqui fica só o que foi entregue de cada um.
CREATE TABLE escoltas (
    id               INTEGER PRIMARY KEY,
    ano              INTEGER NOT NULL,
    mes              INTEGER NOT NULL CHECK (mes BETWEEN 1 AND 12),
    slc              INTEGER,
    situacao         TEXT    NOT NULL DEFAULT 'em_transito'
                     CHECK (situacao IN ('reservada', 'em_transito', 'no_cliente', 'estacionamento', 'finalizada', 'cancelada')),
    viagem           TEXT    NOT NULL DEFAULT '',
    data_solicitacao TEXT,
    motorista        TEXT    NOT NULL DEFAULT '',
    placas           TEXT    NOT NULL DEFAULT '',
    cliente          TEXT    NOT NULL DEFAULT '',
    ponto_encontro   TEXT    NOT NULL DEFAULT '',
    unidade          TEXT    NOT NULL DEFAULT '',
    data_agendamento TEXT,
    hora             TEXT    NOT NULL DEFAULT '',
    qtd_entregas     INTEGER,
    entregas_feitas  INTEGER,
    valor            REAL,
    data_finalizacao TEXT,
    qtd_acl          INTEGER,
    observacao       TEXT    NOT NULL DEFAULT '',
    versao           INTEGER NOT NULL DEFAULT 1,
    criado_em        TEXT    NOT NULL,
    atualizado_em    TEXT    NOT NULL,
    atualizado_por   TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX escoltas_comp ON escoltas (ano, mes);
CREATE INDEX escoltas_slc ON escoltas (slc);
CREATE INDEX escoltas_viagem ON escoltas (viagem);

-- Documento (linha do painel da viagem) marcado como entregue.
CREATE TABLE documentos_entregues (
    escolta_id   INTEGER NOT NULL REFERENCES escoltas (id) ON DELETE CASCADE,
    documento    TEXT    NOT NULL,
    entregue_em  TEXT    NOT NULL,
    entregue_por TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (escolta_id, documento)
);

-- Histórico de cada alteração (quem, quando, antes e depois).
CREATE TABLE historico (
    id         INTEGER PRIMARY KEY,
    em         TEXT    NOT NULL,
    usuario    TEXT    NOT NULL,
    escolta_id INTEGER,
    slc        INTEGER,
    campo      TEXT    NOT NULL,
    antes      TEXT    NOT NULL DEFAULT '',
    depois     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX historico_escolta ON historico (escolta_id, id);
