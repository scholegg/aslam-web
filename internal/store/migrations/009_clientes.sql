-- Administração → Clientes (banco clientes.db): quem gere os usuários
-- (acesso total a Usuários, o perfil administrador) recebe acesso total à
-- tela nova, como o modelo Administrador.
UPDATE usuarios SET acessos = acessos || ';admin_clientes=3'
WHERE (';' || acessos || ';') LIKE '%;admin_usuarios=3;%'
  AND (';' || acessos || ';') NOT LIKE '%;admin_clientes=%';
