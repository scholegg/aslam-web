-- O início da sincronização do painel em cada consulta: com o início da
-- consulta (que vem depois dela), delimita na auditoria do painel os
-- registros que a consulta incluiu ou atualizou (as notificações do sino).
ALTER TABLE consultas ADD COLUMN painel_inicio TEXT NOT NULL DEFAULT '';
