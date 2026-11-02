-- As AEs com desvio de rota registrado pela central de rastreamento da
-- OpenTech (sgrRelNaoConformidades) desde a consulta anterior: o balão do
-- Mapa de Entregas mostra o alerta até a próxima consulta. Trocada inteira
-- a cada consulta; com erro da OpenTech, fica vazia (sem alerta).
CREATE TABLE desvios (
    ae       TEXT PRIMARY KEY,
    em       TEXT    NOT NULL, -- horário do registro mais recente
    consulta INTEGER NOT NULL
);
