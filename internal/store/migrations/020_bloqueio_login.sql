-- Bloqueio do login (01/12/2026): 5 senhas erradas seguidas para o mesmo
-- usuário, de qualquer IP, bloqueiam o login dele por 15 minutos. Fica no
-- banco: reiniciar o servidor não zera a contagem.
--   login_erros:   senhas erradas seguidas na janela de 15 minutos
--   login_erro_em: última tentativa contada
--   bloqueado_ate: até quando o login está bloqueado
ALTER TABLE usuarios ADD COLUMN login_erros INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usuarios ADD COLUMN login_erro_em TEXT;
ALTER TABLE usuarios ADD COLUMN bloqueado_ate TEXT;
