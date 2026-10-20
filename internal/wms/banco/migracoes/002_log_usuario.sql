-- Última ação de cada usuário no WMS (Administração do Aslam → Acessos).
CREATE INDEX log_usuario ON log (usuario COLLATE NOCASE, id);
