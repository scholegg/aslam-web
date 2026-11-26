-- Cliente(s) da carga (AH) e o mercado, MI ou ME (AI), digitados na Nova
-- carga por quem digita o Romaneio: os grupos que alteram o Romaneio
-- recebem os dois campos.
ALTER TABLE cargas ADD COLUMN cliente TEXT NOT NULL DEFAULT '';
ALTER TABLE cargas ADD COLUMN mercado TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO permissoes (grupo, campo) SELECT grupo, 'cliente' FROM permissoes WHERE campo = 'romaneio';
INSERT OR IGNORE INTO permissoes (grupo, campo) SELECT grupo, 'mercado' FROM permissoes WHERE campo = 'romaneio';
