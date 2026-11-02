-- O alerta de desvio de rota saiu (a OpenTech não informa o desvio que o
-- portal mostra): a tabela dele também.
DROP TABLE IF EXISTS desvios;

-- O texto da posição de cada AE em andamento como o monitoramento da
-- OpenTech mostra (REFERENCIAPOSICAO do sgrRetornaDocumentosReferenciaTempo,
-- com os pontos de apoio e os pátios: "Pátio Prodelog Transportes LTDA -
-- JUNDIAI/SP à uma distância de 0,077 km's (L)"). Trocada a cada consulta;
-- com erro da OpenTech, fica a anterior. O Mapa de Entregas lista os
-- caminhões da Prodelog no pátio dela em Jundiaí/SP.
CREATE TABLE locais (
    ae         TEXT PRIMARY KEY,
    referencia TEXT    NOT NULL,
    posicao_em TEXT    NOT NULL DEFAULT '',
    consulta   INTEGER NOT NULL
);
