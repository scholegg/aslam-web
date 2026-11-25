-- Locais de carregamento (24/11/2026): a carga que começa numa unidade e
-- complementa o carregamento em mais uma ou duas. O 1º local é a própria
-- carga (Unidade, Romaneio e, nova, a coluna AF Pedidos); os complementares
-- ficam em locais (seq 2 e 3), cada um com unidade, romaneio e pedidos. A
-- permissão é a do Romaneio (não há coluna própria na matriz).
ALTER TABLE cargas ADD COLUMN pedidos TEXT NOT NULL DEFAULT '';
CREATE TABLE locais (
    carga_id INTEGER NOT NULL,
    seq      INTEGER NOT NULL CHECK (seq BETWEEN 2 AND 3),
    unidade  TEXT NOT NULL,
    romaneio TEXT NOT NULL DEFAULT '',
    pedidos  TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (carga_id, seq)
);
CREATE INDEX locais_unidade ON locais (unidade);
