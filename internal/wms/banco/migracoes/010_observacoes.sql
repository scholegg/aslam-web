-- Observações por filial (26/11/2026): cada observação é um comentário
-- gravado à parte (quem, quando, de qual unidade da carga), nunca
-- sobrescrito. A unidade inicial e cada local de carregamento têm as suas.
-- O campo Observações (AE) de cada carga vira o 1º comentário da unidade
-- inicial, com o autor e a hora da última gravação dele no log (sem log,
-- quem alterou a carga por último).
CREATE TABLE observacoes (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    carga_id INTEGER NOT NULL,
    unidade  TEXT NOT NULL DEFAULT '',
    texto    TEXT NOT NULL,
    login    TEXT NOT NULL DEFAULT '',
    nome     TEXT NOT NULL DEFAULT '',
    em       TEXT NOT NULL
);
CREATE INDEX observacoes_carga ON observacoes (carga_id, id);

INSERT INTO observacoes (carga_id, unidade, texto, login, nome, em)
SELECT c.id, c.unidade, c.observacoes,
       COALESCE((SELECT l.usuario FROM log l WHERE l.carga_id = c.id AND l.coluna = 'AE' AND l.resultado LIKE 'AUTORIZADO%' ORDER BY l.id DESC LIMIT 1), c.alterado_por),
       COALESCE((SELECT l.usuario FROM log l WHERE l.carga_id = c.id AND l.coluna = 'AE' AND l.resultado LIKE 'AUTORIZADO%' ORDER BY l.id DESC LIMIT 1), c.alterado_por),
       COALESCE((SELECT l.em FROM log l WHERE l.carga_id = c.id AND l.coluna = 'AE' AND l.resultado LIKE 'AUTORIZADO%' ORDER BY l.id DESC LIMIT 1), NULLIF(c.alterado_em, ''), c.criado_em)
FROM cargas c WHERE TRIM(c.observacoes) <> '' ORDER BY c.id;

UPDATE cargas SET observacoes = '' WHERE observacoes <> '';
