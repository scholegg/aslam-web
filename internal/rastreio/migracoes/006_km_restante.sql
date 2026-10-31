-- Km das leituras: o km da OpenTech passa a se chamar km percorrido (o que
-- o sgrRetornaQuilometragemVeiculo informa para a viagem); o km calculado
-- passa a ser o km percorrido desde a 1ª leitura do dia da AE (zera a cada
-- dia), no lugar da soma das distâncias entre as posições; o trecho somado
-- dá lugar ao km restante até a próxima entrega
-- (sgrRetornaDocumentosReferenciaTempo). As leituras já gravadas ficam com
-- o km calculado refeito pela regra nova e sem km restante.
ALTER TABLE leituras RENAME COLUMN km_opentech TO km_percorrido;
ALTER TABLE leituras DROP COLUMN km_trecho;
ALTER TABLE leituras DROP COLUMN km_calculado;
ALTER TABLE leituras ADD COLUMN km_calculado REAL;
ALTER TABLE leituras ADD COLUMN km_restante REAL;
UPDATE leituras SET km_calculado = round(km_percorrido - (SELECT k.km_percorrido FROM leituras k
        WHERE k.ae = leituras.ae AND k.km_percorrido IS NOT NULL AND substr(k.lida_em, 1, 10) = substr(leituras.lida_em, 1, 10)
        ORDER BY k.id LIMIT 1), 3)
WHERE km_percorrido IS NOT NULL;
ALTER TABLE viagens DROP COLUMN km_calculado;
