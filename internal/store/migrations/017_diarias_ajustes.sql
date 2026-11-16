-- Ajustes da diária por linha (janela do Ctrl+Alt+H no painel): vazios, a
-- linha segue os parâmetros gerais (franquia e valor da diária).
--   diaria_inicio_dias: dias da chegada até a diária começar a correr
--   diaria_valor_hora:  valor de cada hora de diária (R$)
--   diaria_horas:       horas na diária digitadas à mão (o sistema não recalcula)
ALTER TABLE viagens ADD COLUMN diaria_inicio_dias REAL;
ALTER TABLE viagens ADD COLUMN diaria_valor_hora REAL;
ALTER TABLE viagens ADD COLUMN diaria_horas REAL;
