-- Descarga calculada no Faturamento do WMS, nota a nota: o peso bruto da
-- DANFE × o R$/t do cliente (Administração → Clientes). A linha do painel
-- recebe, no Valor Descarga, a soma das notas dela. Guarda também a DANFE
-- lida, para gravar autorização, peso e pedido quando a nota aparecer no
-- painel (o CSV do roteamento chega até alguns dias depois).
CREATE TABLE fiscal.descargas (
    id            INTEGER PRIMARY KEY,
    chave         TEXT    NOT NULL DEFAULT '',  -- chave de acesso
    numero        TEXT    NOT NULL,             -- nº da NF, sem zeros à esquerda
    numero_venda  TEXT    NOT NULL DEFAULT '',  -- remessa: a venda que ela entrega (a linha pode citar só a venda)
    unidade       TEXT    NOT NULL DEFAULT '',  -- unidade emitente
    cnpj          TEXT    NOT NULL DEFAULT '',  -- cliente da descarga ('' = não se aplica)
    fora          TEXT    NOT NULL DEFAULT '',  -- por que não se aplica
    peso          REAL,                         -- peso bruto, kg
    descarga_ton  REAL,                         -- R$/t usado no cálculo
    descarga      REAL,                         -- R$ (vazio: à espera do R$/t do cliente, ou não se aplica)
    dados         TEXT    NOT NULL,             -- a DANFE lida (JSON)
    no_painel     INTEGER NOT NULL DEFAULT 0,   -- autorização, peso e pedido já gravados no painel
    carga         TEXT    NOT NULL DEFAULT '',  -- carga do WMS que importou (AE)
    criado_em     TEXT    NOT NULL,
    criado_por    TEXT    NOT NULL DEFAULT '',
    alterado_em   TEXT    NOT NULL,
    expira_em     TEXT    NOT NULL              -- fora do painel, espera até aqui
);

CREATE UNIQUE INDEX fiscal.descargas_nota ON descargas (numero, unidade, chave);
CREATE INDEX fiscal.descargas_venda ON descargas (numero_venda);
CREATE INDEX fiscal.descargas_cnpj ON descargas (cnpj);
