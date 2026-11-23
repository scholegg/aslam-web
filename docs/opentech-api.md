# API OpenTech (SIL / GR) — resumo para integração

Fonte: https://wshelp.opentechgr.com.br (Docusaurus, 267 páginas, lidas em 28/10/2026).
Suporte: integracao@opentechgr.com.br · (47) 2101-6120.

## Serviço
- Web Service **SOAP** (ASMX/.NET), namespace `http://tempuri.org/`, SOAPAction `http://tempuri.org/<metodo>`.
- Homologação: `https://wshomologa.opentechgr.com.br/sgropentechhomologacao/sgrOpentech.asmx`
- Produção: `https://ws.opentechgr.com.br/sgropentech/sgropentech.asmx` (alternativos `ws1.` e `ws2.`).
- Não regenerar o cliente a partir do WSDL a cada requisição (a OpenTech muda o WSDL com frequência).
- Todo método devolve `sgrData`: `ReturnDataset` (DataSet .NET em XML: xs:schema + diffgram, uma ou mais tabelas),
  `ReturnDescription` (mensagem de erro/OK), `ReturnID` (código; 0 = sucesso em vários métodos), `ReturnKey` (chave).
- Datas: em geral "AAAA-MM-DD" ou "AAAA-MM-DD HH:MM" (checklist: 'yyyy/MM/dd').

## Login e contexto
1. `sgrLogin(usuario, senha, dominio)` → `ReturnKey` = chave de acesso (vale a sessão inteira; renovar quando vier
   "Chave de Acesso inválida"). Dataset: dsNomeUsuario, dtUltLogin, CdGrupoCli.
   Erros: "Usuário/Senha incorretos ou usuário inativo!", "Versão de Teste expirada!".
2. `sgrListaPASUsuario(chaveacesso)` → CDPAS, DSPAS, NRSRVTAG, CDOPERACAO (PAS = Posto Avançado de Serviço).
3. `sgrListaEmpresasPASUsuario(chaveacesso, cdpas)` → CDCLI (código do cliente na OpenTech) + flags do cliente
   (FLCONTROLETEMP, FLCADASTRO, DSCONTROLECLIENTE1..6, DSCONTROLECARGA...).
- Quase todos os métodos pedem `chaveacesso`, `cdpas`, `cdcliente` (ou `cdcli`/`cdclienteopentech`).
- Erro de permissão: "O usuário atual não tem permissão de acessar dados da empresa: [cdcliente]".

## AE = Autorização de Embarque (a viagem; CDVIAG)
- Situação da AE: 0 Nova, 1 Em andamento, 2 Encerrada, 3 Cancelada.
- Situação do documento (NF/CT-e na AE): 0 nova, 1 Entregue, 5 Chegada ao cliente, 7 Pendente, 8 Cancelado.

## Métodos de leitura úteis ao Mapa de Entregas
| Método | Entrada | Saída principal |
|---|---|---|
| sgrRetornaAEV3 / V2 | cdviag | sgrViagem (placas, motorista, origem/destino, DTPREVINI/FIM, DTINI/FIM, FLSITUACAO, **SituacaoAtualViagem** — Em movimento/Parado/Em Coleta-Entrega/Carregando-Descarregando/Pernoite..., FLIGNICAO, tempos de direção/parado/pernoite, rota, rastreador); sgrProdutos; **sgrDocumentos** (NRDOC, DSSITUACAO, DTPREVISTA, DTREALIZADA, endereço, **VLLAT/VLLONG** do local de entrega, DSNOME, CNPJ); sgrControles |
| sgrRetornaAECompartilhada | cdviag | igual, inclui AEs de embarcadores do cliente |
| sgrRetornaPosEntrega | AE ou nrDocumento ou nrCNPJ (+cdCli) | CDVIAG, placa, motorista, DTPREVISTA, DTREALIZADA, FLSITUACAO, **VLULTPOSLAT/VLULTPOSLONG** (última posição), DTINI/DTFIM |
| sgrRetornaPosicaoFrota | dtposicao, posicaoatual=1 | por veículo: placa, **CDVIAG**, frota, DTPOSICAO, POSICAO (texto), **VLLAT/VLLONG** — a frota inteira numa chamada |
| sgrRetornaUltimaPosicaoVeiculo | nrplaca | DTPOSICAO, VLLAT, VLLONG |
| sgrRetornaPosicaoVeiculo | data (≤ 24 h atrás), nrplaca | trilha: DTPOS, VLLAT, VLLONG, VLVELOCIDADE, CDVIAG, CDROTA |
| sgrRetornaDocumentosReferenciaTempo | — | viagens em andamento por documento: DATAULTIMAPOSICAO, REFERENCIAPOSICAO, **DATAPREVENTREGA**, FLIGNICAO, FLVEICMOV (P/M), **VLDISTANCIARESTANTE**, VIAGEM, DOCUMENTO (NF), VEICULO |
| sgrRetornaAtualizacoesEntregasv1 | — | mudanças nos documentos (fila incremental): CDVIAG, NRDOC, situação, **DTCHEGADACLI, DTINICARREG, DTFIMCARREG, DTSAIDACLI**, VLLAT/VLLONG da baixa, DTALTERACAO, usuário |
| sgrSituacaoViagem | cdviagem | FLSITUACAO, DSSITUACAO, DTINI, DTFIM |
| sgrListaAE / sgrListaAEporData | período (tipo 1 previsto/2 realizado), placa, destinatário... | lista de AEs com placas, motorista, cidades, situação, NRCONTROLECARGA |
| sgrRelHistViagem | cdVeic, período | histórico de posições (DTPOS, VLLAT, VLLONG, ignição; DISTANCIA: o ponto de referência, com Cidade/PtoApoio/PtoRef) |
| sgrRelPosicaoVeiculoV2 | filtros | última posição monitorada por veículo, referência, origem/destino |
| sgrRelColetaseEntregas / ListaEntregas / DesempenhoViagem | período | chegada/saída no cliente, previsto × realizado, janela, tempo de descarga (DT_INIDESCAR/DT_FIMDESCAR), FORAJANELA |
| sgrRetornaJornadaMotorista | período ≤ 31 dias | eventos de jornada |
| sgrListaInformacoesEventosV2 | nrCliente, id | fila de eventos gerados (id incremental) |
| sgrRetornaQuilometragemVeiculo | placa, período | km percorrido (em metros) por viagem |
| sgrRetornaEventosSigna | nmOS | eventos com lat/long (programação/E-cargo) |

## Demais grupos (escrita/cadastro — fora do Mapa)
- Cadastro/consulta de motorista (sgrConsultaPF, sgrAdicionarPessoaFisicaRapidoV3, sgrGerarPessoaFisicaV4, referências) e
  veículo (sgrConsultaVeic, sgrAdicionarVeiculoRapidoCompV5, sgrGerarVeiculoV8); pesquisa normal/expressa (PF e veículo).
- Criação de AE: sgrCriarAEv4 (nacional, simples), sgrGerarAEv9 (Mercosul), v10, v12 (IBGE), v13 (local de origem e escolta);
  depois sgrVerificaCombEsc e sgrVerificaHorarioParaRodar. Erros da AE: códigos -3 a -142 (motorista/veículo não autorizado,
  regra de GR, datas, rota...).
- Ciclo da AE: sgrIniciarViagem, sgrFinalizarViagem, sgrCancelarViagem (só AE Nova), sgrAlterarPrevisaoFimViagem,
  sgrIncluirDocumentoAE, sgrNovaEntregaProdutoV3, sgrAtualizarDocumentoAE (campos 7/8/9 = início/fim carregamento-descarga,
  chegada), **sgrAlterarStatusDoc** (baixa: 1 entregue, 5 chegada, 7 pendente, 8 cancelado, com lat/long e datas),
  sgrCancelarEntrega, trocas de motorista/cavalo/carreta/rota/nota.
- Programação (agenda de cargas), Pedido, Container/lacres, Checklist de veículos, temperatura, listas auxiliares
  (cidades, UF, países, produtos, tipos...).

## Limites citados
- sgrRetornaPosicaoVeiculo: data até 24 h atrás. sgrRetornaJornadaMotorista: ≤ 31 dias. sgrRetornaReservasCliente: ≤ 60 dias.
  sgrRetornaTrocaVeic: ≤ 30 dias. sgrRetornaRotasAlteradas: ≤ 365 dias. AE: previsão de início até 7 dias à frente.

## Conferido em produção (30/10/2026)
- WSDL de produção (`https://ws2.opentechgr.com.br/sgropentech/sgropentech.asmx?WSDL`): namespace `http://tempuri.org/`;
  os parâmetros de sgrLogin, sgrListaPASUsuario, sgrListaEmpresasPASUsuario, sgrRetornaPosicaoFrota,
  sgrRetornaPosicaoVeiculo, sgrRetornaUltimaPosicaoVeiculo, sgrRetornaQuilometragemVeiculo, sgrRetornaAEV3,
  sgrConsultaVeic e sgrRelHistViagem batem com a documentação (nomes, ordem e tipos).
- `sgrRetornaPosicaoVeiculo` devolve só uns 5 minutos de posições a partir de `data` (não "desde a data até agora").
- `sgrRelHistViagem` (cdVeic do `sgrConsultaVeic`, cdViag, DtInicial, DtFinal) devolve o histórico inteiro do período numa
  chamada, tabela `sgrTB`: CDVIAG, NRPLACACAVALO, NRPLACACARRETA, DTPOS, VLLAT, VLLONG, VLVELOCIDADE, FLIGNICAO/IGNICAO (posições a cada ~2 min).
- `sgrRetornaPosicaoFrota` responde "OK" sem linhas para este cliente.
- A AE do painel é o CDVIAG da OpenTech.
- Texto da posição (o ponto de referência), em produção:
  - `sgrRelHistViagem`, `DISTANCIA` (vazio sem os parâmetros): com `Cidade` "1639 - NOVA ERA/MG À UMA DISTÂNCIA DE 1,463 KM (S)"
    (código e cidade mais próxima); com `PtoApoio` "ESTADO DE MINAS - ENTREGA - NOVA ERA/MG À UMA DISTÂNCIA DE 0,072 KM (NO)";
    com `PtoRef` "TEGMA CONC - ITABIRA/MG À UMA DISTÂNCIA DE 25,484 KM (SE)"; com os três, o mais próximo deles.
    `Cidade` acrescenta uns 2 s a 48 h de histórico (771 pontos).
  - `sgrRetornaDocumentosReferenciaTempo`, `REFERENCIAPOSICAO` (todas as viagens em andamento numa chamada), em minúsculas:
    "POSTO MASUT / TREVÃO / SHELL - RONDONOPOLIS/MT à uma distância de 0,434 km's (L)"; no cliente, só o nome ("MINERVA S.A").
  - Com os três parâmetros, o caminhão no cliente vem com o nome dele e a cidade do cliente:
    "FRIGORIFICO MINERVA SA - ARARAQUARA/SP À UMA DISTÂNCIA DE 0,015 KM ()" (só com `Cidade`, no mesmo ponto:
    "4882 - AMERICO BRASILIENSE/SP À UMA DISTÂNCIA DE 4,455 KM (SO)").
  - O Aslam usa o `Cidade` da trilha: a cidade/UF é o trecho antes de "À UMA DISTÂNCIA", depois do último " - "
    (`opentech.CidadeReferencia`); texto sem cidade aparece inteiro.
- Outros campos com a posição da viagem (30/10/2026):
  - `sgrRetornaDocumentosReferenciaTempo`: `REFERENCIAPOSICAO` preenchido em 18 das 97 linhas (documentos); no cliente,
    só o nome ("MINERVA S.A", "GMAP SUPERMERCADOS", "VALE GRANDE INDUSTRIA E COMERCIO DE ALIMENTOS S/A"); traz também
    DATAULTIMAPOSICAO, FLVEICMOV (P/M) e VLDISTANCIARESTANTE (km).
  - `sgrRetornaDataUltimaPosicaoVeiculoV3(rastreador, cdEmpRastrea)` (CDENDRASTR e CDEMPRASTREA do `sgrRetornaAEV3`):
    DTPOSICAO, VLLAT, VLLONG, **CIDADE** já como "AMERICO BRASILIENSE/SP" e CodIBGE; o `referencia` (nome do cliente) da
    documentação não veio, nem com o caminhão no cliente.
  - `sgrRelPosicaoVeiculoV2` (REFERENCIA): HTTP 500 com a lista de cavalos. `sgrRetornaAEV3`: `SituacaoAtualViagem` vazio.
- Viagens em andamento (30/10/2026): `sgrRelRelacaoAutorizacaoEmbarqueV2` só com `flAndamento = true` (os outros filtros
  false, códigos 0, previsão de início num período largo) devolve numa chamada (0,3 s), tabela `sgrTB`, as 69 AEs em
  andamento (NRAE, placas, motorista, transportadora, SITUACAO "EM ANDAMENTO"); as 69 conferem com o `sgrRetornaAEV3`.
  O `sgrRetornaDocumentosReferenciaTempo` trouxe 63 delas. A cidade da trilha (`sgrRelHistViagem` com `Cidade`) e o
  `CIDADE` do `sgrRetornaDataUltimaPosicaoVeiculoV3` foram iguais nas 69, no mesmo horário. Das 71 AEs abertas no painel,
  9 já estavam concluídas (8) ou canceladas (1) na OpenTech. A lista de cada consulta fica gravada no rastreio.db
  (tabela `andamento`, trocada inteira; com erro da OpenTech, fica a anterior): o Mapa de Entregas mantém nos cards a
  viagem do mês anterior já entregue até ela sair dessa lista (concluída).
- AEs canceladas (08/11/2026): o mesmo `sgrRelRelacaoAutorizacaoEmbarqueV2` só com `flCancelada = true` (os outros filtros false, a previsão de início no período) devolve só as canceladas, SITUACAO "CANCELADA": 13 AEs de 01/10 a 07/01, em 2 s. A sincronização tira do painel as linhas delas antes de ler o painel (a AE que substitui a cancelada vem com as mesmas notas, o mesmo veículo e motorista).
- Desvio de rota (01/11/2026): nenhum método diz se o veículo está fora da rota agora. O `sgrRelNaoConformidades`
  (tabela `sgrTbNConf`: CDVIAG, DTNCONF, CDTPNCONF, DSTIPONCONF, DSDESC, MMNCONF, NRPLACAVEIC) traz o que a central de
  rastreamento registrou: em 60 dias, 1.351 não conformidades das nossas viagens, 192 de desvio de rota em 126 AEs — tipo
  58 DESVIO DE ROTA (34, "OCORRÊNCIAS OPERACIONAIS") e 1345 INFORMATIVO - DESVIO DE ROTA (158, "OCORRÊNCIAS
  ADMINISTRATIVAS"); MMNCONF: "Foi identificado o desvio de rota para viagem em questão...". Sem registro da volta à
  rota. Uma chamada: 13 a 16 s (2 dias, com ou sem `cdTpNConf`); 60 dias passam de 1 min. Sem linhas, a descrição é
  "OK". Usado por pouco tempo para um alerta no balão (só desde a consulta anterior) e retirado: a AE 37835559, em
  desvio no monitoramento do portal, não tinha registro (só FALTA INICIO DE VIAGEM); o "fora de rota" do portal não
  sai pela API (nem nos eventos nem nos métodos de posição).
  O `sgrRetornaAEV3` traz a rota da viagem (CDROTA/DSROTA, "22195726 - MATUPA/SANTOS"), mas `sgrListaCidadesRota` e
  `sgrListaTrechosRota` respondem "Rota solicitada não existe, não está vinculada a empresa ou não possui trechos" e
  `sgrListaRotas`, "Não existem rotas vinculadas a empresa!". O `sgrListaInformacoesEventosV2` (eventos gerados, com
  `id` de integração), chamado sem `id` com autorização (02/11/2026): "Nenhum registro encontrado."
- Texto da posição do monitoramento: o `REFERENCIAPOSICAO` do `sgrRetornaDocumentosReferenciaTempo` traz os pontos de
  apoio e os pátios ("Pátio Prodelog Transportes LTDA - JUNDIAI/SP à uma distância de 0,077 km's (L)", com
  DATAULTIMAPOSICAO); a trilha (`sgrRelHistViagem` com `Cidade`) só traz a cidade. Gravado por AE a cada consulta
  (rastreio.db, `locais`): o Mapa de Entregas lista as viagens da Prodelog no pátio dela em Jundiaí/SP.

## Painel de Entregas do portal (SIL) × integração (conferido em 30/10/2026)
Exportação "Acompanhamento dos documentos" do portal (`PainelEntregas.aspx`, 30/10 20h19, 724 notas de 474 AEs) comparada,
nota a nota, com a integração em 10 AEs de amostra (20 notas: em viagem, no cliente, em entrega, entregues, exportação).
As colunas são as mesmas da planilha que o Aslam importa no painel.

| Coluna do portal | Método (campo) | Conferência |
|---|---|---|
| Cidade origem | `sgrRetornaAEV3` sgrViagem (DSCIDORIGEM) | 20/20 |
| Aut. de embarque | `sgrRetornaAEV3` (CDVIAG) | 20/20 |
| Situação | `sgrRetornaAEV3` sgrDocumentos (DSSITUACAO); também `sgrRelColetaEntregaListaEntregas` (DSSITUACAO) | 20/20; lista: 623/623 notas encontradas |
| Situação tempo entrega/tratativa | não existe na integração: o portal calcula (abaixo) | — |
| Documento | `sgrRetornaAEV3` sgrDocumentos (NRDOC, texto livre: "202885 E 90444", "89763/ZMOU8897019") | 20/20 |
| Destinatário | `sgrRetornaAEV3` sgrDocumentos (DSNOME, nome do local de entrega) | 18/20: o portal mostra "FRILARA" e "...SÃO PAULO" onde a integração, o `sgrRetornaPJ` e o `sgrListaDestinatarios` têm "FRIGORIFICO FRILARA" e "...SÃO APULO" |
| Cidade / Estado destinatário | `sgrRetornaAEV3` sgrDocumentos (DSNOMECID: cidade e UF) | 20/20 |
| Motorista 1 | `sgrRetornaAEV3` (DSMOTORISTA1) | 20/20 |
| Placa veículo / Placa carreta | `sgrRetornaAEV3` (NRPLACACAVALO / NRPLACACARRETA; char com espaços, como no portal) | 20/20 |
| Transportadora | `sgrRelRelacaoAutorizacaoEmbarqueV2` (DSTRANSPORTADORA) | 20/20 (o DSNOMETRANSP do AEV3 vem abreviado: 15/20) |
| Previsão início | `sgrRetornaAEV3` (DTPREVINI) | 20/20 |
| Início da primeira viagem | `sgrRetornaAEV3` (DTINI) | 19/20 (nota incluída depois do início fica vazia no portal) |
| Previsão entrega | `sgrRetornaAEV3` sgrDocumentos (DTPREVISTA); em andamento, também `sgrRetornaDocumentosReferenciaTempo` (DATAPREVENTREGA) | 20/20; 4/4 |
| Chegada no cliente | `sgrRelColetaseEntregas` (dtChegadaCli; por placa e período, tipo P) | 20/20 |
| Saída do cliente | `sgrRelColetaseEntregas` (dtSaidaCli) | 20/20 (o DTREALIZADA do AEV3 é a baixa, não a saída: 10/20) |
| Observação | não existe na integração (texto do portal) | — |

- **Situação tempo entrega/tratativa** (regra inferida das 724 linhas, não documentada): com chegada no cliente, compara a
  chegada com a previsão de entrega; até 30 min antes ou depois é NO PRAZO, antes disso ADIANTADA, depois ATRASADA. Entregue sem
  chegada registrada: a data realizada (DTREALIZADA) no lugar da chegada. Em viagem: ATRASADA com a previsão já vencida;
  POSSÍVEL ATRASO quando a distância restante (`sgrRetornaDocumentosReferenciaTempo`, VLDISTANCIARESTANTE) dividida pelas horas até
  a previsão passa de uns 25 km/h (no prazo: até 25,1 km/h; possível atraso: a partir de 25,2 km/h); senão, NO PRAZO.
- O `sgrRetornaAEV3` traz campos fora da documentação: DTPREVFIMRECALC (previsão de fim recalculada), VLDISTPREV (km previsto),
  vlKMPercorrido, vlTempoTotalViagem.
- `sgrRelDesempenhoViagem` (com cdviagem) veio vazio. `sgrRelColetaEntregaListaEntregas` ignorou o filtro de placa (devolveu as
  792 notas do período). `sgrRetornaAtualizacoesEntregasv1` não foi chamado: é uma fila que avança a cada leitura.

## Sincronização do painel (internal/sincronia, a partir de 31/10/2026)
O painel não usa mais o CSV: a cada consulta do rastreio (40 min), antes das posições, as notas vêm assim (as regras de
gravação, os bloqueios do que foi feito à mão e a Situação tempo estão no README, "Painel pela OpenTech"):

| Dado | Método | Chamadas por consulta |
|---|---|---|
| AEs do período (previsão de início do 1º dia do mês anterior a +60 dias; andamento, aguardando, concluídas) | `sgrRelRelacaoAutorizacaoEmbarqueV2` (flCancelada=false) | 1 |
| Notas, situação, previsão e data realizada | `sgrRelColetaEntregaListaEntregas` (tiporelatorio P, até +30 dias) | 1 |
| Distância restante (Possível atraso no painel; Km restante no mapa) | `sgrRetornaDocumentosReferenciaTempo` | 1 (o painel e o rastreio usam a mesma resposta) |
| Cidade/UF, motorista e as notas da AE nova | `sgrRetornaAEV3` | 1 por AE nova (até 150) |
| Chegada e saída | `sgrRelColetaseEntregas` (por placa, tipo P) | 1 por placa: em andamento + concluídas recentes; 1 vez por dia, todas com nota sem saída |

Ensaio em 30/10/2026 (respostas reais da produção contra uma cópia do banco): 758 AEs no período; 27 AEs novas detalhadas;
38 notas novas (8 de setembro que o painel nunca teve, 30 de 30-31/10); 34 atualizadas (situação, chegada, saída, tempo);
nenhuma duplicada; 156 placas na conferência completa, 71 numa consulta normal. As 33 chamadas do `sgrRetornaAEV3` levaram 5 s.

- **`sgrRelColetaseEntregas` sem placa devolve as viagens de todos os clientes da OpenTech** (35 MB, 77.866 linhas de 50.381
  AEs, em 30/10/2026). Por isso a sincronização sempre manda a placa; com ela, a resposta é a mesma do relatório completo
  filtrado pelo cavalo (conferido em 3 placas). O relatório não traz o número da nota (cdDoc é outro código): vale a AE
  (cdViag), o destinatário (dsNome), a previsão (PrevChegadaCli, igual à DTPREVISTA da lista de entregas) e a data
  realizada (dtrealizada, igual à DTREALIZADA da lista).
- **O dsNome do relatório de chegadas nem sempre é o DSNOME da lista de entregas** (16/11/2026): o do relatório é o
  destinatário do detalhe da AE (o que o painel grava); a lista às vezes traz outro nome para a mesma nota (o local da
  entrega?): AE 37950444, nota 91610, "T&C FOODS COMERCIO E DISTRIBUICAO LTDA" no relatório e "COSTA MEAT DISTRIBUIDORA
  DE ALIMENTOS LTDA" na lista; AE 37952219, nota 91629, "REZENDE E KONCIKOSKI..." × "GET DISTRIBUIDORA DE ALIMENTOS
  S/A"; AE 37924966, nota 91509, "MULTI ALIMENTOS CDD LTDA." × "REZENDE ALIMENTOS CDD LTDA". A previsão e a data
  realizada são iguais nos dois; a sincronização casa por elas quando o nome não bate (`sincronia.casarChegadas`).
- O `sgrRelColetaEntregaListaEntregas` traz notas de AEs que não estão na relação de AEs (88 em 30/10/2026); a sincronização
  só olha as AEs da relação.
- A OpenTech às vezes volta para PENDENTE a nota de uma AE concluída, com outra previsão (ex.: AE 37443364, nota 89415): o
  painel mantém a nota entregue.
- Algumas notas vêm com texto livre no número (ex.: um CNPJ, "54.500.699/0001-88", na AE 37250133): entram como vêm.

## Unificação das chamadas da consulta (31/10/2026)
Conferido em produção, no mesmo instante, em 6 caminhões em viagem:

| Mudança | Antes | Agora | Conferência |
|---|---|---|---|
| Km percorrido | `sgrRetornaQuilometragemVeiculo` (metros, soma das linhas da AE; ~4 s por caminhão) | `vlKMPercorrido` do `sgrRetornaAEV3` (km, 2 casas; <0,2 s); o antigo fica de reserva | 6/6 iguais (2.342.186 m = 2.342,19 km) |
| AEs em andamento do rastreio | `sgrRelRelacaoAutorizacaoEmbarqueV2` só com flAndamento (1 chamada) | a relação da sincronização do painel, da mesma consulta (0 chamada) | as duas: as mesmas 74 AEs |
| Posição da frota | `sgrRetornaPosicaoFrota` (1 chamada) | saiu | sempre vazia para este cliente |
| AE fora da lista | `sgrRetornaAEV3` na conferência e de novo na leitura | um detalhe por AE na consulta | — |

O `sgrRetornaDocumentosReferenciaTempo` não substitui as chamadas por caminhão: traz DATAULTIMAPOSICAO (igual à do
`sgrRetornaUltimaPosicaoVeiculo`, 6/6) e REFERENCIAPOSICAO (o mesmo texto da trilha), mas não latitude, longitude nem
velocidade, e não vem para AE sem nota em andamento (8 de 74). O `sgrRetornaUltimaPosicaoVeiculo` também traz CIDADE e
CDIBGE (cidade sem UF), não usados.

## Lentidão da consulta (31/10/2026)
O `sgrRelColetaseEntregas` por placa leva de 24 a 53 s (medido em produção; com um período de 8 ou 40 dias, o mesmo).
Com ~71 placas por consulta, uma de cada vez, a sincronização do painel levava de 30 a 36 minutos (a primeira do dia,
completa, 64 minutos), e as posições do mapa eram lidas meia hora depois do horário. Correção: só as placas com nota
que já chegou ao cliente na OpenTech e ainda sem chegada ou saída no painel, 4 chamadas ao mesmo tempo.

## Inclusão de documentos (notas fiscais), pesquisada em 23/11/2026
Páginas da documentação (wshelp) e o WSDL de produção; nenhum método de escrita foi chamado.

| Método | Para quê | Parâmetros (WSDL) | Documento |
|---|---|---|---|
| `sgrIncluirDocumentoAE` | inclui documentos numa AE existente | chaveacesso, cdpas, **cdclienteopentech**, cdviagem, documentos | `sgrDocumentoAE` |
| `sgrNovaEntregaProdutoV3` | idem (a página não tem a tabela de parâmetros; vieram do WSDL) | chaveacesso, cdpas, cdcliente, cdviagem, documentos | `sgrDocumentoProdutosSeqV2` |
| `sgrIncluirDocumentosEntregas` | documentos de entrega **sem AE** (devolve CDDOC, NRDOC, TPDOC, FLSITUACAO, DSSITUACAO) | chaveacesso, cdpas, cdcliente, cdtransp, dtemissaodoc ("AAAA-MM-DD"), documentos | `sgrDocumentoProdutosSeqV2` |

- **`sgrDocumentoAE`, obrigatórios na documentação:** nrDoc (até 20), tpDoc (`sgrListaTipoDocumento`: CDDOC), valorDoc,
  tpOperacao (`sgrListaTiposOperacao`: CDTPOP), dtPrevista ("AAAA-MM-DD hh:mm"), cdCidIBGE (`sgrListaCidades`: CDIBGE), dsRua (até 50),
  nrRua (até 6), Latitude/Longitude (0 sem a informação), dsNome (até 50), qtVolumes, qtPecas e produtos (ao menos um `sgrProduto`:
  cdprod de `sgrListaProdutos` e valor). CNPJ/CPF do emitente, do destinatário e do embarcador são opcionais.
- **No WSDL** (23/11/2026), a classe tem 42 campos, nesta ordem: nrDoc, tpDoc, valorDoc, tpOperacao, dtPrevista, dtPrevistaSaida, cdCidIBGE,
  dsRua, nrRua, complementoRua, dsBairro, nrCep, nrFone1, nrFone2, nrCnpjCPFEmbarcador, cdEmbarcadorCliente, nrCnpjCPFEmitente,
  nrCnpjCPFDestinatario, nrCnpjCpfDestinatarioSequencia, Latitude, Longitude, dsNome, qtVolumes, qtPecas, nrControleCliente1..10, produtos,
  vlCubagem, vlPeso, cdTransp, flTrocaNota, cdTrocaNota, cdProgramacaoDestinatario, flReentrega (nillable). Os numéricos e a data são
  obrigatórios na estrutura (minOccurs 1; vão com 0); os textos, não (vão em branco). `sgrProduto`: cdprod, cdprodutocliente (opcional), valor.
  A documentação não cita nrControleCliente7..10, cdTrocaNota nem flReentrega.
- **Erros (Quadro 4, "Documento"):** -99 cidade não cadastrada, previsão inválida, nome ou endereço do local de entrega vazio, tipo de
  documento ou de operação inválido, operação de coleta/entrega não permitida ao cliente; 99 produto obrigatório, AE finalizada ou
  cancelada; -110 documento já na AE, já usado em outra AE ou já entregue (não reutilizável); -999 erro geral (vínculo, código do documento).
- **No portal**, o cadastro manual pede só número, tipo de documento, CNPJ, tipo de operação, produto e valor (o portal deve completar o
  resto pelo cadastro do destinatário). Se a API aceita o mesmo mínimo, só o teste mostra: o `aslam opentech incluir-documento` manda esses
  seis dados e o resto em branco ou 0 (a previsão como "0001-01-01T00:00:00", o mínimo do .NET), e a resposta diz o que falta.
