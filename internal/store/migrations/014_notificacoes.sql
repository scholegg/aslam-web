-- Notificações (sino do painel e do Mapa de Entregas): a mais recente que
-- cada usuário já viu em cada canal ("painel": consultas à OpenTech, pelo
-- id da consulta no rastreio.db; "chegadas": notas que chegaram ao
-- cliente, pelo id da auditoria). O número no sino conta as mais novas.
CREATE TABLE IF NOT EXISTS notificacoes_vistas (
    usuario_id INTEGER NOT NULL REFERENCES usuarios (id) ON DELETE CASCADE,
    canal      TEXT    NOT NULL,
    ultima     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (usuario_id, canal)
) WITHOUT ROWID;
