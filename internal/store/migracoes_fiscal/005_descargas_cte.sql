-- CTe do frete de cada nota do Faturamento do WMS, importado do DACTE em
-- PDF na coluna Número CTe da carga (26/11/2026): o número do CT-e e a
-- chave de acesso dele. A linha do painel que cita a nota recebe o mesmo
-- número no CTe do frete.
ALTER TABLE fiscal.descargas ADD COLUMN cte_frete TEXT NOT NULL DEFAULT '';
ALTER TABLE fiscal.descargas ADD COLUMN cte_chave TEXT NOT NULL DEFAULT '';
