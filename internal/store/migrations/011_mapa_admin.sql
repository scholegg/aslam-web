-- Administração do Mapa de Entregas (no próprio mapa, para os
-- administradores do sistema): o Relatório de Km sai do acesso "Km
-- percorrido" e vira item próprio; quem tinha o km continua com o
-- relatório. Busca e MI/ME são itens novos: ninguém tem até ser marcado no
-- painel do mapa.
UPDATE usuarios SET acessos = acessos || ';mapa_relatorio=1'
WHERE (';' || acessos || ';') LIKE '%;mapa_km=1;%'
  AND (';' || acessos || ';') NOT LIKE '%;mapa_relatorio=%';
