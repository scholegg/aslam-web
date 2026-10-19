-- Perfil "visualizacao": só abre o mapa de viagens. A CHECK do perfil não se
-- altera no SQLite; como na 002, a coluna é trocada sem recriar a tabela,
-- para não apagar em cascata as sessões.
ALTER TABLE usuarios RENAME COLUMN perfil TO perfil_antigo;
ALTER TABLE usuarios ADD COLUMN perfil TEXT NOT NULL DEFAULT 'operador' CHECK (perfil IN ('admin', 'operador', 'visualizacao'));
UPDATE usuarios SET perfil = perfil_antigo;
ALTER TABLE usuarios DROP COLUMN perfil_antigo;
