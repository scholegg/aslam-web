-- Km percorrido no trajeto (Mapa de Entregas, banco rastreio.db): quem
-- gere os usuários (acesso total a Usuários, o perfil administrador)
-- recebe a visualização, como o modelo Administrador; os demais, pela
-- grade de Administração → Usuários.
UPDATE usuarios SET acessos = acessos || ';mapa_km=1'
WHERE (';' || acessos || ';') LIKE '%;admin_usuarios=3;%'
  AND (';' || acessos || ';') NOT LIKE '%;mapa_km=%';
