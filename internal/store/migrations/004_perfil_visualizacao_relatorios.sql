-- Perfil "visualizacao_relatorios": mapa de viagens e relatórios. Mesma troca
-- de coluna da 003, sem recriar a tabela (as sessões continuam abertas).
ALTER TABLE usuarios RENAME COLUMN perfil TO perfil_antigo;
ALTER TABLE usuarios ADD COLUMN perfil TEXT NOT NULL DEFAULT 'operador' CHECK (perfil IN ('admin', 'operador', 'visualizacao', 'visualizacao_relatorios'));
UPDATE usuarios SET perfil = perfil_antigo;
ALTER TABLE usuarios DROP COLUMN perfil_antigo;
