-- Última posição do veículo em cada leitura (sgrRetornaUltimaPosicaoVeiculo):
-- o horário, a latitude e a longitude que a OpenTech informa. ultima_parada
-- = 1 quando o horário é o mesmo da leitura anterior da AE (a posição não
-- foi atualizada entre as duas consultas).
ALTER TABLE leituras ADD COLUMN ultima_posicao_em TEXT NOT NULL DEFAULT '';
ALTER TABLE leituras ADD COLUMN ultima_lat REAL;
ALTER TABLE leituras ADD COLUMN ultima_lng REAL;
ALTER TABLE leituras ADD COLUMN ultima_parada INTEGER NOT NULL DEFAULT 0;
