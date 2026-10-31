-- O resultado da sincronização do painel em cada consulta (o botão de
-- notificação do painel): notas novas, atualizadas e o erro. NULL: a
-- consulta não sincronizou o painel.
ALTER TABLE consultas ADD COLUMN painel_novas INTEGER;
ALTER TABLE consultas ADD COLUMN painel_alteradas INTEGER;
ALTER TABLE consultas ADD COLUMN painel_erro TEXT NOT NULL DEFAULT '';
