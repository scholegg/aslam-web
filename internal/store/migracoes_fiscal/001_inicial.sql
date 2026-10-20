-- Banco fiscal (fiscal.db), anexado como "fiscal" às conexões do aslam.db.
-- viagem_id é o id da linha do painel (viagens, no aslam.db): entre
-- arquivos não há chave estrangeira, e o store mantém a ligação.

-- Uma linha por NF citada no Documento da linha do painel.
CREATE TABLE fiscal.notas (
    id           INTEGER PRIMARY KEY,
    viagem_id    INTEGER NOT NULL,
    ordem        INTEGER NOT NULL DEFAULT 0,  -- posição no Documento
    numero       TEXT    NOT NULL,            -- nº da NF, sem zeros à esquerda
    unidade      TEXT    NOT NULL DEFAULT '', -- unidade emitente (lida na DANFE)
    chave        TEXT    NOT NULL DEFAULT '', -- chave de acesso, 44 dígitos
    peso         REAL,                        -- peso bruto, kg
    autorizacao  TEXT,                        -- protocolo de autorização (data/hora)
    cte_frete    TEXT    NOT NULL DEFAULT '',
    criado_em    TEXT    NOT NULL,
    alterado_em  TEXT    NOT NULL,
    alterado_por TEXT    NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX fiscal.notas_viagem ON notas (viagem_id, numero);
CREATE INDEX fiscal.notas_numero ON notas (numero);

-- Uma linha por entrega (linha do painel), só quando há algum valor.
CREATE TABLE fiscal.entregas (
    viagem_id           INTEGER PRIMARY KEY,
    gastos_descargas    REAL,
    valor_dif_descarga  REAL,
    cte_diarias         TEXT NOT NULL DEFAULT '',
    cte_frete_devolucao TEXT NOT NULL DEFAULT '',
    alterado_em         TEXT NOT NULL,
    alterado_por        TEXT NOT NULL DEFAULT ''
);
