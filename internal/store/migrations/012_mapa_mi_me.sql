-- Mapa de Entregas: o item "MI e ME" vira dois, MI e ME (cada um libera a
-- sua caixinha). Quem tinha o item fica com os dois.
UPDATE usuarios SET acessos = trim(replace(';' || acessos || ';', ';mapa_mercado=1;', ';mapa_mi=1;mapa_me=1;'), ';')
WHERE (';' || acessos || ';') LIKE '%;mapa_mercado=1;%';
