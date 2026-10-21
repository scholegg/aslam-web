-- Acesso por tela: cada usuário tem um nível (1 visualização, 2 edição,
-- 3 acesso total) em cada tela, gravado como "painel=3;mapa=1". Os perfis
-- viram modelos: cada usuário recebe a grade equivalente ao perfil que tinha.
ALTER TABLE usuarios ADD COLUMN acessos TEXT NOT NULL DEFAULT '';
UPDATE usuarios SET acessos = CASE perfil
    WHEN 'admin' THEN 'painel=3;mapa=1;relatorios=1;wms=3;admin_usuarios=3;admin_acessos=1;admin_parametros=3;admin_auditoria=1;admin_dados=3;admin_fiscais=2;admin_migracao=3;admin_backup=3'
    WHEN 'operador' THEN 'painel=3;relatorios=1'
    WHEN 'visualizacao' THEN 'mapa=1'
    WHEN 'visualizacao_relatorios' THEN 'mapa=1;relatorios=1'
    ELSE '' END;
