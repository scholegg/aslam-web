-- Administração do Mapa: o item "Km percorrido" vira quatro — Km
-- percorrido, Km calculado e Km restante (cada um no balão do caminhão) e
-- AEs paradas e notificações. Quem tinha o item fica com os quatro.
UPDATE usuarios SET acessos = trim(replace(';' || acessos || ';', ';mapa_km=1;',
        ';mapa_km_percorrido=1;mapa_km_calculado=1;mapa_km_restante=1;mapa_paradas=1;'), ';')
WHERE (';' || acessos || ';') LIKE '%;mapa_km=1;%';
