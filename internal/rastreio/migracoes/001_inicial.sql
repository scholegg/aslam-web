-- Rastreio das viagens pela OpenTech: a cada consulta (de 40 em 40
-- minutos), o km percorrido de cada AE aberta, o que a OpenTech informa e
-- o calculado pelas posições do caminhão.

-- Cada consulta à OpenTech.
CREATE TABLE consultas (
    id           INTEGER PRIMARY KEY,
    iniciada_em  TEXT    NOT NULL,
    terminada_em TEXT    NOT NULL DEFAULT '',
    aes          INTEGER NOT NULL DEFAULT 0, -- AEs lidas
    erro         TEXT    NOT NULL DEFAULT ''
);

-- Uma leitura por AE em cada consulta. km_opentech: o que a OpenTech
-- informa para a viagem (sgrRetornaQuilometragemVeiculo); km_calculado: a
-- soma das distâncias entre as posições recebidas até esta consulta;
-- km_trecho: o que esta consulta somou.
CREATE TABLE leituras (
    id           INTEGER PRIMARY KEY,
    consulta_id  INTEGER NOT NULL REFERENCES consultas (id) ON DELETE CASCADE,
    ae           TEXT    NOT NULL,
    placa        TEXT    NOT NULL DEFAULT '',
    km_opentech  REAL,
    km_calculado REAL    NOT NULL DEFAULT 0,
    km_trecho    REAL    NOT NULL DEFAULT 0,
    lat          REAL,
    lng          REAL,
    posicao_em   TEXT    NOT NULL DEFAULT '', -- horário da última posição
    referencia   TEXT    NOT NULL DEFAULT '', -- texto da posição (OpenTech)
    lida_em      TEXT    NOT NULL,
    erro         TEXT    NOT NULL DEFAULT '',
    UNIQUE (consulta_id, ae)
);
CREATE INDEX leituras_ae ON leituras (ae, id);

-- Estado do cálculo de cada AE: o km somado e o último ponto aceito, de
-- onde a próxima consulta continua. encerrada_em: a AE foi entregue e teve
-- a última leitura.
CREATE TABLE viagens (
    ae             TEXT    PRIMARY KEY,
    placa          TEXT    NOT NULL DEFAULT '',
    km_calculado   REAL    NOT NULL DEFAULT 0,
    pontos         INTEGER NOT NULL DEFAULT 0,
    desde          TEXT    NOT NULL DEFAULT '', -- 1ª posição usada no cálculo
    ult_lat        REAL,
    ult_lng        REAL,
    ult_posicao_em TEXT    NOT NULL DEFAULT '',
    encerrada_em   TEXT    NOT NULL DEFAULT '',
    criada_em      TEXT    NOT NULL,
    alterada_em    TEXT    NOT NULL
) WITHOUT ROWID;
