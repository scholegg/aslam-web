-- AEs do painel que não estão em andamento na OpenTech e já foram
-- conferidas (sgrRetornaAEV3): concluída (2) ou cancelada (3) não muda
-- mais, e a AE deixa de ser lida. fim: o fim da viagem na OpenTech.
CREATE TABLE situacoes (
    ae           TEXT    PRIMARY KEY,
    codigo       INTEGER NOT NULL,
    descricao    TEXT    NOT NULL DEFAULT '',
    fim          TEXT    NOT NULL DEFAULT '',
    conferida_em TEXT    NOT NULL
) WITHOUT ROWID;
CREATE INDEX situacoes_fim ON situacoes (codigo, fim);
