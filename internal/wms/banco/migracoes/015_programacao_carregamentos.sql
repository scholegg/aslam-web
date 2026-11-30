-- Programação de carregamentos (30/11/2026): a folha A4 impressa (PDF) do
-- WMS, no modelo da planilha de programação da unidade.
--
-- Campos novos: o tipo de carregamento (AK, a seção da folha: carne com
-- osso, caixaria...) e o destino (AM, cidade ou país), pelo PCP; o tipo de
-- veículo (AL), pela Mesa de Contratação.
ALTER TABLE cargas ADD COLUMN tipo_carregamento TEXT NOT NULL DEFAULT '';
ALTER TABLE cargas ADD COLUMN tipo_veiculo TEXT NOT NULL DEFAULT '';
ALTER TABLE cargas ADD COLUMN destino TEXT NOT NULL DEFAULT '';

INSERT OR IGNORE INTO permissoes (grupo, campo) VALUES
    ('PCP', 'tipo_carregamento'), ('PCP', 'destino'), ('MESA', 'tipo_veiculo');

-- As listas (editáveis em Administração do WMS → Listas). Os pesos de
-- referência do rodapé da folha começam vazios: "NOME: PESO".
INSERT OR IGNORE INTO listas (lista, valor) VALUES
    ('tipos_carregamento', 'Carne com osso'), ('tipos_carregamento', 'Caixaria'),
    ('tipos_veiculo', 'Carreta'), ('tipos_veiculo', 'Container'), ('tipos_veiculo', 'Bitruck'),
    ('tipos_veiculo', 'LS quarto eixo'), ('tipos_veiculo', 'Vanderleia');
