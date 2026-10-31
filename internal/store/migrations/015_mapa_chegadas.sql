-- Administração do Mapa: o item "Notificações de chegada" (o sino das notas
-- que chegaram ao cliente). Quem tem "AEs paradas e notificações" começa
-- com ele.
UPDATE usuarios SET acessos = acessos || ';mapa_chegadas=1'
WHERE (';' || acessos || ';') LIKE '%;mapa_paradas=1;%'
  AND (';' || acessos || ';') NOT LIKE '%;mapa_chegadas=%';
