-- Competência = a antiga aba mensal, agora com ano. Existe mesmo vazia:
-- a importação cria a competência como o Excel criava a aba.
CREATE TABLE competencias (
    ano       INTEGER NOT NULL,
    mes       INTEGER NOT NULL CHECK (mes BETWEEN 1 AND 12),
    criada_em TEXT    NOT NULL,
    PRIMARY KEY (ano, mes)
) WITHOUT ROWID;

-- Uma linha por documento, como na planilha (colunas A:AR, menos as três
-- fórmulas, que são calculadas na leitura com os parâmetros vigentes).
CREATE TABLE viagens (
    id                    INTEGER PRIMARY KEY,
    ano                   INTEGER NOT NULL,
    mes                   INTEGER NOT NULL,
    ordem                 INTEGER NOT NULL,
    documento_chave       TEXT    NOT NULL DEFAULT '',

    cidade_origem         TEXT NOT NULL DEFAULT '',
    aut_embarque          TEXT NOT NULL DEFAULT '',
    situacao              TEXT NOT NULL DEFAULT '',
    situacao_tempo        TEXT NOT NULL DEFAULT '',
    documento             TEXT NOT NULL DEFAULT '',
    destinatario          TEXT NOT NULL DEFAULT '',
    cidade_destinatario   TEXT NOT NULL DEFAULT '',
    estado_destinatario   TEXT NOT NULL DEFAULT '',
    motorista             TEXT NOT NULL DEFAULT '',
    placa_veiculo         TEXT NOT NULL DEFAULT '',
    placa_carreta         TEXT NOT NULL DEFAULT '',
    transportadora        TEXT NOT NULL DEFAULT '',
    data_pedido           TEXT,
    data_hora_nfe         TEXT,
    previsao_inicio       TEXT,
    inicio_viagem         TEXT,
    previsao_entrega      TEXT,
    chegada_cliente       TEXT,
    saida_cliente         TEXT,
    cte_diarias           TEXT NOT NULL DEFAULT '',
    gastos_descargas      REAL,
    valor_dif_descarga    REAL,
    peso                  REAL,
    obs_valor_descarga    TEXT NOT NULL DEFAULT '',
    motivo_descarga       TEXT NOT NULL DEFAULT '',
    local                 TEXT NOT NULL DEFAULT '',
    area_responsavel      TEXT NOT NULL DEFAULT '',
    motivo_diarias        TEXT NOT NULL DEFAULT '',
    comercial             TEXT NOT NULL DEFAULT '',
    pedido                TEXT NOT NULL DEFAULT '',
    tem_diarias           TEXT NOT NULL DEFAULT '',
    tem_descarga          TEXT NOT NULL DEFAULT '',
    mes_competencia       TEXT NOT NULL DEFAULT '',
    observacoes           TEXT NOT NULL DEFAULT '',
    caso_devolucao        INTEGER,
    obs_devolucao         TEXT NOT NULL DEFAULT '',
    valor_frete_devolucao REAL,
    cte_frete_devolucao   TEXT NOT NULL DEFAULT '',
    semana_embarque       INTEGER,
    semana_entrega        INTEGER,
    revisada              INTEGER,

    versao                INTEGER NOT NULL DEFAULT 1,
    criado_em             TEXT    NOT NULL,
    atualizado_em         TEXT    NOT NULL,
    atualizado_por        TEXT    NOT NULL DEFAULT '',

    FOREIGN KEY (ano, mes) REFERENCES competencias (ano, mes)
);

CREATE INDEX viagens_competencia ON viagens (ano, mes, ordem);
CREATE INDEX viagens_documento   ON viagens (ano, mes, documento_chave);

-- Histórico da calculadora R$/Tonelada (antiga aba "Cálculos Descarga").
CREATE TABLE calculos_descarga (
    id                INTEGER PRIMARY KEY,
    criado_em         TEXT    NOT NULL,
    ano               INTEGER NOT NULL,
    mes               INTEGER NOT NULL,
    mes_nome          TEXT    NOT NULL,
    cliente           TEXT    NOT NULL DEFAULT '',
    documento         TEXT    NOT NULL,
    peso              REAL    NOT NULL,
    valor_descarga    REAL,
    rs_ton            REAL,
    valor_solicitado  REAL    NOT NULL,
    rs_ton_solicitado REAL    NOT NULL,
    viagem_id         INTEGER REFERENCES viagens (id) ON DELETE SET NULL,
    usuario           TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX calculos_competencia ON calculos_descarga (ano, mes, criado_em);

CREATE TABLE usuarios (
    id            INTEGER PRIMARY KEY,
    login         TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    nome          TEXT    NOT NULL,
    senha_hash    TEXT    NOT NULL,
    perfil        TEXT    NOT NULL CHECK (perfil IN ('admin', 'operador')),
    ativo         INTEGER NOT NULL DEFAULT 1,
    trocar_senha  INTEGER NOT NULL DEFAULT 0,
    criado_em     TEXT    NOT NULL,
    atualizado_em TEXT    NOT NULL,
    ultimo_login  TEXT
);

-- Só o hash do token vai ao banco: um vazamento do arquivo não entrega sessões.
CREATE TABLE sessoes (
    token_hash TEXT    PRIMARY KEY,
    usuario_id INTEGER NOT NULL REFERENCES usuarios (id) ON DELETE CASCADE,
    csrf       TEXT    NOT NULL,
    criada_em  TEXT    NOT NULL,
    expira_em  TEXT    NOT NULL,
    ultimo_uso TEXT    NOT NULL,
    ip         TEXT    NOT NULL DEFAULT '',
    agente     TEXT    NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE INDEX sessoes_usuario ON sessoes (usuario_id);

-- Toda alteração: quem, quando, onde, de quê para quê.
CREATE TABLE auditoria (
    id           INTEGER PRIMARY KEY,
    em           TEXT    NOT NULL,
    usuario_id   INTEGER,
    usuario_nome TEXT    NOT NULL DEFAULT '',
    acao         TEXT    NOT NULL,
    viagem_id    INTEGER,
    ano          INTEGER,
    mes          INTEGER,
    documento    TEXT    NOT NULL DEFAULT '',
    campo        TEXT    NOT NULL DEFAULT '',
    antes        TEXT    NOT NULL DEFAULT '',
    depois       TEXT    NOT NULL DEFAULT '',
    detalhe      TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX auditoria_em        ON auditoria (em);
CREATE INDEX auditoria_viagem    ON auditoria (viagem_id);
CREATE INDEX auditoria_documento ON auditoria (documento);

-- Parâmetros com vigência: vale a linha de maior vigente_desde <= data.
CREATE TABLE parametros (
    id            INTEGER PRIMARY KEY,
    chave         TEXT NOT NULL,
    valor         REAL NOT NULL,
    vigente_desde TEXT NOT NULL,
    observacao    TEXT NOT NULL DEFAULT '',
    criado_por    TEXT NOT NULL DEFAULT '',
    criado_em     TEXT NOT NULL,
    UNIQUE (chave, vigente_desde)
);

INSERT INTO parametros (chave, valor, vigente_desde, observacao, criado_por, criado_em) VALUES
    ('diaria_valor',   800, '2000-01-01', 'Valor da fórmula original do Excel (800/24 por hora)', 'sistema', strftime('%Y-%m-%dT%H:%M:%S', 'now')),
    ('franquia_horas',  48, '2000-01-01', 'Data/Hora Início = Chegada + 2 dias',                  'sistema', strftime('%Y-%m-%dT%H:%M:%S', 'now')),
    ('alerta_horas',    48, '2000-01-01', 'Alerta 48h do painel original',                        'sistema', strftime('%Y-%m-%dT%H:%M:%S', 'now'));
