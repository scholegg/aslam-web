-- A carga do WMS de cada nota do Faturamento: o resultado (a tabela
-- CALCULO DESCARGA) é montado por carga, inclusive depois, quando o R$/t
-- do cliente chega.
ALTER TABLE fiscal.descargas ADD COLUMN carga_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX fiscal.descargas_carga ON descargas (carga_id);
