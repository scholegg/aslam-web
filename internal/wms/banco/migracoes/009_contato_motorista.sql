-- Contato Motorista (coluna AJ): o contato do motorista ou do gestor
-- imediato dele, em texto livre, na janela Transporte. Começa com os grupos
-- que alteram o Motorista; o administrador muda em Permissões.
ALTER TABLE cargas ADD COLUMN contato_motorista TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO permissoes (grupo, campo) SELECT grupo, 'contato_motorista' FROM permissoes WHERE campo = 'motorista';
