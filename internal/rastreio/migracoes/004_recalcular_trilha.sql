-- A trilha passou a vir do histórico da viagem (sgrRelHistViagem): o
-- sgrRetornaPosicaoVeiculo da 1ª consulta devolveu só uns 5 minutos de
-- posições por AE. Zera o estado do cálculo para a próxima consulta somar
-- cada AE desde o início da viagem; as leituras já gravadas ficam.
DELETE FROM viagens;
