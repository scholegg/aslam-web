-- Cliente e Entregas (quantidade e feitas) saem da tela e do banco: os
-- documentos e as entregas vêm da viagem no painel.
ALTER TABLE escoltas DROP COLUMN cliente;
ALTER TABLE escoltas DROP COLUMN qtd_entregas;
ALTER TABLE escoltas DROP COLUMN entregas_feitas;
DELETE FROM historico WHERE campo IN ('cliente', 'qtd_entregas');

-- Viagens (AE) do painel com entrega no RJ que já entraram sozinhas no
-- controle: cada uma entra uma vez, mesmo que a escolta mude de viagem.
CREATE TABLE viagens_painel (
    viagem      TEXT    PRIMARY KEY,
    escolta_id  INTEGER REFERENCES escoltas (id) ON DELETE SET NULL,
    incluida_em TEXT    NOT NULL
);
