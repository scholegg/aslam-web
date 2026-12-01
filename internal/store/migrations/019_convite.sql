-- Código de convite (01/12/2026): o usuário só cadastra a própria senha
-- (primeiro acesso ou senha esquecida) com um código gerado pelo gestor de
-- usuários. Vale 30 minutos e uma única vez; no banco fica só o hash.
--   convite_hash:   SHA-256 do código (vazio: nenhum código pendente)
--   convite_expira: até quando o código vale
--   convite_erros:  códigos errados digitados para o usuário (no limite, o
--                   código é cancelado)
ALTER TABLE usuarios ADD COLUMN convite_hash TEXT;
ALTER TABLE usuarios ADD COLUMN convite_expira TEXT;
ALTER TABLE usuarios ADD COLUMN convite_erros INTEGER NOT NULL DEFAULT 0;
