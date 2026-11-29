-- PCP e Recebimentos (29/11/2026).
--
-- O grupo PCP é o único (além do ADMIN) que abre carga nova; a Logística
-- deixa de editar unidade, datas, romaneio (e pedidos), cliente, MI/ME,
-- pesos e observações, que passam ao PCP. A opção "Confirmação de carga"
-- da matriz (o botão Confirmar da parte de um local e o card de pendentes)
-- começa só no PCP.
INSERT OR IGNORE INTO permissoes (grupo, campo) VALUES
    ('PCP', 'unidade'), ('PCP', 'data_carregamento'), ('PCP', 'data_entrega'), ('PCP', 'romaneio'),
    ('PCP', 'cliente'), ('PCP', 'mercado'), ('PCP', 'volume_previsto'), ('PCP', 'peso_maximo'),
    ('PCP', 'observacoes'), ('PCP', 'confirmar_carga');
DELETE FROM permissoes WHERE grupo = 'LOGISTICA' AND campo IN
    ('unidade', 'data_carregamento', 'data_entrega', 'romaneio', 'cliente', 'mercado', 'volume_previsto', 'peso_maximo', 'observacoes');

-- Transferência: a carga marcada na Nova carga vai para a unidade de
-- destino, onde nasce o Recebimento (tipo 'R', carga_origem = a carga da
-- origem), com os dados da carga e os seus próprios horários e campos.
ALTER TABLE cargas ADD COLUMN tipo TEXT NOT NULL DEFAULT '';
ALTER TABLE cargas ADD COLUMN unidade_destino TEXT NOT NULL DEFAULT '';
ALTER TABLE cargas ADD COLUMN carga_origem INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cargas ADD COLUMN unidade_origem TEXT NOT NULL DEFAULT '';
CREATE INDEX cargas_origem ON cargas (carga_origem) WHERE carga_origem > 0;
