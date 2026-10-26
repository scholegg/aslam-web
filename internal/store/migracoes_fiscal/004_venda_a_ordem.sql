-- A venda à ordem (CFOP 5118/5119/6118/6119) não entra no Faturamento do
-- WMS: a descarga e o peso são os da nota de remessa (5923/6923). As já
-- gravadas saem; antes, a remessa do par guarda o nº da venda (a linha do
-- painel pode citar só a venda).
UPDATE fiscal.descargas SET numero_venda = (
    SELECT v.numero FROM fiscal.descargas v
    WHERE v.unidade = descargas.unidade AND json_extract(v.dados, '$.RefRemessa') = descargas.numero
      AND json_extract(v.dados, '$.Cfop') IN ('5118', '6118')
    ORDER BY v.id LIMIT 1)
WHERE numero_venda = '' AND json_extract(dados, '$.Cfop') IN ('5923', '6923')
  AND EXISTS (SELECT 1 FROM fiscal.descargas v
    WHERE v.unidade = descargas.unidade AND json_extract(v.dados, '$.RefRemessa') = descargas.numero
      AND json_extract(v.dados, '$.Cfop') IN ('5118', '6118'));

DELETE FROM fiscal.descargas WHERE json_extract(dados, '$.Cfop') IN ('5118', '5119', '6118', '6119');

-- O resultado do Faturamento de uma carga é só a última importação dela:
-- as notas de importações anteriores (criadas antes) saem da carga.
UPDATE fiscal.descargas SET carga_id = 0
WHERE carga_id > 0 AND criado_em < (SELECT MAX(d.criado_em) FROM fiscal.descargas d WHERE d.carga_id = descargas.carga_id);
