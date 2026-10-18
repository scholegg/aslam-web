-- Senha opcional: usuário cadastrado sem senha (senha_hash NULL) cria a
-- própria senha no primeiro acesso. Troca a coluna NOT NULL por uma que
-- aceita NULL sem recriar a tabela, para não apagar em cascata as sessões.
ALTER TABLE usuarios RENAME COLUMN senha_hash TO senha_hash_antiga;
ALTER TABLE usuarios ADD COLUMN senha_hash TEXT;
UPDATE usuarios SET senha_hash = senha_hash_antiga;
ALTER TABLE usuarios DROP COLUMN senha_hash_antiga;
