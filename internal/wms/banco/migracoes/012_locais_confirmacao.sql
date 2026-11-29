-- Confirmação dos locais de carregamento (29/11/2026): quem abre a carga
-- só indica as unidades adicionais; cada uma fica pendente até os usuários
-- dela (que editam o Romaneio) preencherem os dados de carregamento e
-- confirmarem. Os locais de antes foram preenchidos por quem abriu a carga:
-- contam como confirmados por ele, na abertura.
ALTER TABLE locais ADD COLUMN confirmado_em TEXT NOT NULL DEFAULT '';
ALTER TABLE locais ADD COLUMN confirmado_por TEXT NOT NULL DEFAULT '';
UPDATE locais SET
    confirmado_em = COALESCE((SELECT NULLIF(c.criado_em, '') FROM cargas c WHERE c.id = locais.carga_id), '2026-11-29T00:00:00'),
    confirmado_por = COALESCE((SELECT NULLIF(c.criado_por, '') FROM cargas c WHERE c.id = locais.carga_id), 'migração 012');
CREATE INDEX locais_pendentes ON locais (unidade) WHERE confirmado_em = '';
