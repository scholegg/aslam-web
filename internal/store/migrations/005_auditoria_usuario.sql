-- Última alteração de cada usuário (Administração → Acessos): sem o índice,
-- a consulta percorreria a auditoria inteira a cada atualização da tela.
CREATE INDEX auditoria_usuario ON auditoria (usuario_id, id);
