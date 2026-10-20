-- Banco do WMS de Expedição: arquivo SQLite próprio (wms.db), separado do
-- banco do controle de viagens (aslam.db). Cada aba da planilha
-- WMS_Frigorifico_Estrutura.xlsx virou uma tabela.

-- CARGAS (tblCargas): uma linha = um veículo/carregamento. Status (W) e
-- permanência (AA) são calculados na leitura, nunca gravados.
CREATE TABLE cargas (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    unidade             TEXT NOT NULL DEFAULT '',
    data_carregamento   TEXT NOT NULL DEFAULT '',  -- AAAA-MM-DD
    data_entrega        TEXT NOT NULL DEFAULT '',
    romaneio            TEXT NOT NULL DEFAULT '',
    container           TEXT NOT NULL DEFAULT '',
    placa_cavalo        TEXT NOT NULL DEFAULT '',
    placa_carreta       TEXT NOT NULL DEFAULT '',
    motorista           TEXT NOT NULL DEFAULT '',
    transportador       TEXT NOT NULL DEFAULT '',
    h_chegada           TEXT NOT NULL DEFAULT '',  -- AAAA-MM-DDTHH:MM:SS (horário local)
    h_peso_entrada      TEXT NOT NULL DEFAULT '',
    h_inicio_embarque   TEXT NOT NULL DEFAULT '',
    h_fim_embarque      TEXT NOT NULL DEFAULT '',
    h_peso_saida        TEXT NOT NULL DEFAULT '',
    h_faturamento       TEXT NOT NULL DEFAULT '',
    h_rastreabilidade   TEXT NOT NULL DEFAULT '',
    h_dcpoa             TEXT NOT NULL DEFAULT '',
    h_laudo             TEXT NOT NULL DEFAULT '',
    h_csn               TEXT NOT NULL DEFAULT '',
    h_liberacao_viagem  TEXT NOT NULL DEFAULT '',
    h_saida             TEXT NOT NULL DEFAULT '',
    nota_fiscal         TEXT NOT NULL DEFAULT '',
    numero_cte          TEXT NOT NULL DEFAULT '',
    numero_ae           TEXT NOT NULL DEFAULT '',
    versao              INTEGER NOT NULL DEFAULT 1,
    criado_por          TEXT NOT NULL DEFAULT '',
    criado_em           TEXT NOT NULL DEFAULT '',
    alterado_por        TEXT NOT NULL DEFAULT '',
    alterado_em         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX cargas_data ON cargas(data_carregamento);
CREATE INDEX cargas_patio ON cargas(h_saida, h_chegada);

-- _LISTAS: origem das validações (unidades, transportadores, motoristas).
CREATE TABLE listas (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    lista  TEXT NOT NULL,
    valor  TEXT NOT NULL,
    ativo  INTEGER NOT NULL DEFAULT 1,
    UNIQUE (lista, valor COLLATE NOCASE)
);

-- _CONFIG: parâmetros gerais.
CREATE TABLE config (
    chave  TEXT PRIMARY KEY,
    valor  TEXT NOT NULL DEFAULT ''
);
INSERT INTO config (chave, valor) VALUES
    ('unidade_padrao', 'Sinop - MT'),
    ('meta_permanencia_h', '6'),
    ('meta_embarque_h', '3'),
    ('meta_documentacao_h', '2'),
    ('bloquear_fora_grupo', 'SIM'),
    ('edicao_retroativa_dias', '2'),
    ('email_admin', ''),
    ('intervalo_verificacao_s', '45'),
    ('manutencao_ativa', 'NÃO'),
    ('manutencao_por', ''),
    ('manutencao_em', ''),
    ('manutencao_motivo', ''),
    ('manutencao_sinal', '');

-- _PERMISSOES (matriz): campos liberados a cada grupo. ADMIN não entra
-- aqui: pode tudo.
CREATE TABLE permissoes (
    grupo  TEXT NOT NULL,
    campo  TEXT NOT NULL,
    PRIMARY KEY (grupo, campo)
);

-- _PERMISSOES (cadastro de usuários): o login é o do Aslam.
CREATE TABLE usuarios (
    login         TEXT PRIMARY KEY COLLATE NOCASE,
    grupo         TEXT NOT NULL,
    unidade       TEXT NOT NULL DEFAULT '',
    ativo         INTEGER NOT NULL DEFAULT 1,
    alterado_por  TEXT NOT NULL DEFAULT '',
    alterado_em   TEXT NOT NULL DEFAULT ''
);

-- _LOG: auditoria automática. Nunca é editado; só recebe linhas.
CREATE TABLE log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    em         TEXT NOT NULL,
    usuario    TEXT NOT NULL,
    grupo      TEXT NOT NULL DEFAULT '',
    carga_id   INTEGER,
    coluna     TEXT NOT NULL DEFAULT '',
    campo      TEXT NOT NULL DEFAULT '',
    anterior   TEXT NOT NULL DEFAULT '',
    novo       TEXT NOT NULL DEFAULT '',
    resultado  TEXT NOT NULL,
    detalhe    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX log_carga ON log(carga_id, id);
CREATE INDEX log_resultado ON log(resultado, id);

-- Matriz padrão da planilha (letras → campos).
INSERT INTO permissoes (grupo, campo) VALUES
    ('LOGISTICA', 'unidade'), ('LOGISTICA', 'data_carregamento'), ('LOGISTICA', 'data_entrega'),
    ('LOGISTICA', 'romaneio'), ('LOGISTICA', 'container'), ('LOGISTICA', 'transportador'),
    ('LOGISTICA', 'h_liberacao_viagem'),
    ('PORTARIA', 'placa_cavalo'), ('PORTARIA', 'placa_carreta'), ('PORTARIA', 'motorista'),
    ('PORTARIA', 'h_chegada'), ('PORTARIA', 'h_saida'),
    ('BALANCA', 'h_peso_entrada'), ('BALANCA', 'h_peso_saida'),
    ('EXPEDICAO', 'h_inicio_embarque'), ('EXPEDICAO', 'h_fim_embarque'),
    ('FATURAMENTO', 'h_faturamento'), ('FATURAMENTO', 'nota_fiscal'), ('FATURAMENTO', 'numero_cte'),
    ('QUALIDADE', 'h_rastreabilidade'), ('QUALIDADE', 'h_dcpoa'), ('QUALIDADE', 'h_laudo'),
    ('QUALIDADE', 'h_csn'), ('QUALIDADE', 'numero_ae');

-- Unidades da planilha. Transportadores e motoristas da planilha eram
-- exemplos; ficam para o cadastro (ou para a importação da planilha).
INSERT INTO listas (lista, valor) VALUES
    ('unidades', 'Sinop - MT'), ('unidades', 'Cuiabá - MT'),
    ('unidades', 'Rondonópolis - MT'), ('unidades', 'Água Boa - MT');
