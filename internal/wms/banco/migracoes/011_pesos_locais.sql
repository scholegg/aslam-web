-- Pesos dos locais de carregamento (26/11/2026): cada local complementar
-- tem o seu Peso Pedido e o seu Peso Máximo (kg); os da carga são os da
-- unidade inicial. A tela soma os da carga e os dos locais no total.
ALTER TABLE locais ADD COLUMN peso_pedido TEXT NOT NULL DEFAULT '';
ALTER TABLE locais ADD COLUMN peso_maximo TEXT NOT NULL DEFAULT '';
