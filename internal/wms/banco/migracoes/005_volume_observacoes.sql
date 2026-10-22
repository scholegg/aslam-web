-- Colunas novas da carga (AD e AE, depois da planilha original): o volume
-- previsto, em kg, e as observações. Preenchidas pela Logística (o
-- administrador do WMS muda em Permissões).
ALTER TABLE cargas ADD COLUMN volume_previsto TEXT NOT NULL DEFAULT '';
ALTER TABLE cargas ADD COLUMN observacoes TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO permissoes (grupo, campo) VALUES ('LOGISTICA', 'volume_previsto'), ('LOGISTICA', 'observacoes');
