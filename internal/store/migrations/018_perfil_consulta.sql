-- Perfil (modelo de acesso) "consulta" (01/12/2026): vê o painel, o mapa
-- com todos os itens, os relatórios e o WMS, sem gravar nada. Mesma troca
-- de coluna da 004, sem recriar a tabela (as sessões continuam abertas).
ALTER TABLE usuarios RENAME COLUMN perfil TO perfil_antigo;
ALTER TABLE usuarios ADD COLUMN perfil TEXT NOT NULL DEFAULT 'operador' CHECK (perfil IN ('admin', 'operador', 'visualizacao', 'visualizacao_relatorios', 'consulta'));
UPDATE usuarios SET perfil = perfil_antigo;
ALTER TABLE usuarios DROP COLUMN perfil_antigo;
