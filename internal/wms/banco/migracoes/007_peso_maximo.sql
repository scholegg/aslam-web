-- Peso Máximo (coluna AG, 26/11/2026): o peso máximo da carga, em kg, como
-- o Peso Pedido (coluna AD, que se chamava Volume Previsto). Começa com os
-- mesmos grupos do Peso Pedido; o administrador muda em Permissões.
ALTER TABLE cargas ADD COLUMN peso_maximo TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO permissoes (grupo, campo) SELECT grupo, 'peso_maximo' FROM permissoes WHERE campo = 'volume_previsto';
