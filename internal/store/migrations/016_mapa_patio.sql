-- Administração do Mapa: o item "Desvio de rota" (alerta no balão) deu
-- lugar ao "Pátio Prodelog" (as AEs da Prodelog no pátio dela em
-- Jundiaí/SP, ao lado das AEs em vermelho). Quem tinha o desvio marcado
-- fica com o pátio.
UPDATE usuarios SET acessos = trim(replace(';' || acessos || ';', ';mapa_desvio=', ';mapa_patio='), ';')
WHERE (';' || acessos || ';') LIKE '%;mapa_desvio=%';
