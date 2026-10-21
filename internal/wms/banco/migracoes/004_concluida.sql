-- Carga concluída: com a Saída registrada e todas as notas da AE com CTe, a
-- carga sai da tela do WMS (antes saía só com a Saída). As cargas que já
-- tinham saído ficam concluídas desde a Saída: continuam fora da tela.
ALTER TABLE cargas ADD COLUMN concluida_em TEXT NOT NULL DEFAULT '';
UPDATE cargas SET concluida_em = h_saida WHERE h_saida <> '';
CREATE INDEX cargas_concluida ON cargas(concluida_em);
