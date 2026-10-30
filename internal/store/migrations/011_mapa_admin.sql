-- Administração do Mapa de Entregas (no próprio mapa, para quem tem acesso
-- total nele): quem gere os usuários (acesso total a Usuários) passa a ter
-- acesso total ao mapa, como o modelo Administrador. O Relatório de Km sai
-- do acesso "Km percorrido" e vira item próprio: quem tinha o km continua
-- com o relatório. Busca e MI/ME são itens novos: ninguém tem até ser
-- marcado no painel do mapa.
UPDATE usuarios SET acessos = trim(replace(';' || acessos || ';', ';mapa=1;', ';mapa=3;'), ';')
WHERE (';' || acessos || ';') LIKE '%;admin_usuarios=3;%'
  AND (';' || acessos || ';') LIKE '%;mapa=1;%';

UPDATE usuarios SET acessos = acessos || ';mapa_relatorio=1'
WHERE (';' || acessos || ';') LIKE '%;mapa_km=1;%'
  AND (';' || acessos || ';') NOT LIKE '%;mapa_relatorio=%';
