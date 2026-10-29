-- Relatório de Km (botão do Mapa de Entregas): a velocidade da posição mais
-- recente da trilha em cada leitura (linha vermelha com velocidade 0) e os
-- relatórios gerados, com as AEs que cada um listou como concluídas (cada
-- AE encerrada sai uma vez só nos relatórios de cada usuário).
ALTER TABLE leituras ADD COLUMN velocidade REAL;

CREATE TABLE relatorios (
    id        INTEGER PRIMARY KEY,
    gerado_em TEXT    NOT NULL,
    usuario   TEXT    NOT NULL, -- login de quem gerou
    viagens   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX relatorios_usuario ON relatorios (usuario, gerado_em);

CREATE TABLE relatorio_concluidas (
    relatorio_id INTEGER NOT NULL REFERENCES relatorios (id) ON DELETE CASCADE,
    ae           TEXT    NOT NULL,
    PRIMARY KEY (relatorio_id, ae)
) WITHOUT ROWID;
