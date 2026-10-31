-- Pausa das consultas à OpenTech (Administração → Dados completos e Dados
-- Fiscais), numa linha só. pendente: um horário da grade passou, ou a
-- consulta foi interrompida, com a pausa ligada; ao retomar, a consulta
-- roda na hora.
CREATE TABLE pausa (
    id       INTEGER PRIMARY KEY CHECK (id = 1),
    pausada  INTEGER NOT NULL DEFAULT 0,
    desde    TEXT    NOT NULL DEFAULT '',
    por      TEXT    NOT NULL DEFAULT '',
    pendente INTEGER NOT NULL DEFAULT 0
);
INSERT INTO pausa (id) VALUES (1);
