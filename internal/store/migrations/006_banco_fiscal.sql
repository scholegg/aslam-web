-- Marca de que os dados fiscais (peso, autorização da NF-e, descarga e
-- CTe) já foram copiados para o banco fiscal (fiscal.db). As colunas
-- antigas de viagens ficam congeladas: não são mais lidas nem gravadas.
-- Com a marca e o fiscal.db vazio, o sistema não sobe (o arquivo sumiu:
-- restaure-o do backup em vez de recopiar valores antigos).
CREATE TABLE banco_fiscal (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    copiado_em TEXT NOT NULL
);
