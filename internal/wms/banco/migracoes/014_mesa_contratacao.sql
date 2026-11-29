-- Mesa de Contratação (29/11/2026): o grupo MESA passa a ser o único que
-- preenche o transporte da carga: placas (cavalo e carreta), motorista, o
-- contato do motorista, container e transportadora. Saem da Portaria (que
-- fica com a Chegada e a Saída) e da Logística (que fica com a Liberação).
INSERT OR IGNORE INTO permissoes (grupo, campo) VALUES
    ('MESA', 'placa_cavalo'), ('MESA', 'placa_carreta'), ('MESA', 'motorista'), ('MESA', 'contato_motorista'),
    ('MESA', 'container'), ('MESA', 'transportador');
DELETE FROM permissoes WHERE grupo IN ('PORTARIA', 'LOGISTICA') AND campo IN
    ('placa_cavalo', 'placa_carreta', 'motorista', 'contato_motorista', 'container', 'transportador');
