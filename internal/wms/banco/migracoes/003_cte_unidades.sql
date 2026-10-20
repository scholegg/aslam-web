-- Nota fiscal (X) e CTe (Y) passam a vir do banco fiscal do Aslam, pela AE
-- da carga: não são mais digitados na carga nem entram na matriz de
-- permissões. O CTe do frete de cada nota é gravado por quem o
-- administrador habilita (pode_cte).
ALTER TABLE usuarios ADD COLUMN pode_cte INTEGER NOT NULL DEFAULT 0;
DELETE FROM permissoes WHERE campo IN ('nota_fiscal', 'numero_cte');

-- Unidades habilitadas: as três que emitem as notas.
INSERT INTO listas (lista, valor) SELECT 'unidades', 'Matupá - MT'
    WHERE NOT EXISTS (SELECT 1 FROM listas WHERE lista = 'unidades' AND valor = 'Matupá - MT' COLLATE NOCASE);
INSERT INTO listas (lista, valor) SELECT 'unidades', 'Nova Canaã do Norte - MT'
    WHERE NOT EXISTS (SELECT 1 FROM listas WHERE lista = 'unidades' AND valor = 'Nova Canaã do Norte - MT' COLLATE NOCASE);
INSERT INTO listas (lista, valor) SELECT 'unidades', 'Sinop - MT'
    WHERE NOT EXISTS (SELECT 1 FROM listas WHERE lista = 'unidades' AND valor = 'Sinop - MT' COLLATE NOCASE);
UPDATE listas SET ativo = CASE WHEN valor IN ('Matupá - MT', 'Nova Canaã do Norte - MT', 'Sinop - MT') THEN 1 ELSE 0 END
    WHERE lista = 'unidades';
