# Aslam Web — Controle de Viagens

Reescrita do painel Aslam (add-in VSTO do Excel com WebView2) como sistema web.

- **Servidor:** Go, com páginas renderizadas no servidor e fragmentos para o htmx
- **Navegador:** htmx 2, Tailwind CSS v4 e um `app.js` em JavaScript puro (CSP estrita, sem `eval` e sem script inline)
- **Banco:** SQLite em modo WAL, com um escritor e leitores concorrentes, mais cache por competência
- **Tempo real:** Server-Sent Events, para que uma alteração apareça nas outras telas abertas em menos de 1 s
- **Deploy:** um executável estático com tudo embutido (templates, CSS, fontes, PDFium em WebAssembly)

## Rodar localmente

```bash
make dev                 # ou ./build.ps1 dev no Windows
go run ./cmd/aslam usuario criar -login admin -nome "Administrador" -perfil admin
```

Abra http://127.0.0.1:8080.

Para publicar:

- **Fly.io:** siga [deploy/FLY.md](deploy/FLY.md). Usa uma máquina em São Paulo e réplica contínua do banco no Tigris.
- **VPS própria:** siga [deploy/INSTALACAO.md](deploy/INSTALACAO.md).

| Comando | O que faz |
|---|---|
| `aslam serve` | sobe o site (configuração em `deploy/aslam.env.example`) |
| `aslam usuario criar` / `senha` | cria usuário ou redefine senha |
| `aslam importar-planilha -arquivo X.xlsx [-ano 2026] [-simular]` | importa a pasta de trabalho antiga ou uma planilha parecida (sem `-ano`, o ano vem das datas) |
| `aslam backup -destino arquivo.db` | cópia consistente do banco |

## O que foi preservado

Tudo o que o painel antigo fazia, com as mesmas regras:

- **Status por AE.** Cada viagem tem um único status, que decide os cards, os filtros e o dashboard. A ordem de prioridade é: Em atraso ou Possível atraso pelo 1º documento, depois Alerta 48h, Em viagem, Entregue e, por fim, Aguardando descarga.
- **Regras da importação (agora pela OpenTech, sem CSV).** Escolha do mês pela Previsão de Início, casamento por Documento, preservação de linha com Saída preenchida e Revisada = 0 nas linhas novas. Depois de gravar, preenche Motivo, Local e Área e recalcula as semanas ISO pela menor data da AE. Veja "Painel pela OpenTech" abaixo.
- **Importação de DANFE.** Chave de acesso, protocolo, peso bruto/líquido e pedido; pares de venda e remessa; desempate pelo mês do protocolo e pela placa; soma do peso por linha. Para quem tem acesso total em Clientes, faz também o mesmo que o botão de Administração → Clientes (CNPJ do destinatário pelo CFOP, verificação dos já cadastrados, cadastro dos novos e a janela de vendedor, representante e descarga); o resumo de Clientes vem no fim do aviso.
- **Painéis de edição.** Datas (correção de previsão só com Revisada = 0), observações, devolução, descarga e calculadora R$/t, que grava no histórico e na Valor Dif Descarga.
- **Painel de alertas.** Aberto pelo card Alertas 48h; o painel de atrasos do Ctrl+Alt+A foi removido.
- **Busca e filtros.** As palavras-chave `REVISADA`, `S31` e `S32`, além dos tooltips de datas e observações.
- **Dashboard completo.** KPIs com variação contra o mês anterior, evolução, mapa, transportadoras, operação no cliente, semana de entrega, movimentações, Liberação de veículos e Descargas e diárias (mês × mês).

## O que mudou de propósito

| Antes (Excel) | Agora |
|---|---|
| Abas JANEIRO..DEZEMBRO, sem ano | Competência mês + ano, com histórico de vários anos |
| Sem login | Login com acesso por tela (Administração → Usuários: em cada tela, sem acesso, visualização, edição ou acesso total; os modelos operador/administrador/visualização/visualização + relatórios preenchem a grade), exclusão de usuários e auditoria de cada alteração |
| — | Mapa de Entregas (para quem tem a tela liberada): viagens do mês atual e as do mês anterior ainda não entregues (sem escolha de mês nem de semana de embarque), por estado de destino, um caminhão por viagem aberta e o balão das diárias correndo. O caminhão fica na última posição informada pela OpenTech (rastreio.db: a Última posição ou o último ponto da trilha, o mais recente; o balão mostra a cidade de referência em destaque verde, a cidade/UF do último texto de posição da OpenTech: "MIGUEL ANTONIO DE OLIVEIRA AMPERE M E - AMPERE/PR À UMA DISTÂNCIA DE 3,381 KM" → AMPERE/PR, o trecho antes da distância e depois do último " - ", com UF conferida; texto sem cidade, como só o nome do cliente, aparece inteiro; viagem concluída na OpenTech: "Viagem concluída na OpenTech em DD/MM HH:MM" no lugar da cidade); viagem cancelada na OpenTech não aparece no mapa (cards, estados, semanas e caminhões); sem ela (viagem já encerrada na OpenTech ou ainda sem leitura), na cidade de origem (`origensMapa`: Sinop, Matupá e Nova Canaã do Norte); com outra origem, no estado da próxima entrega, como antes. Caminhões no mesmo ponto se espalham numa espiral pequena; a contagem por estado continua pelo destino. Sem o card Possível atraso (essas viagens contam em Em viagem; o Painel e os Relatórios continuam com ele); o card No cliente tem Aguardando (alguma nota em CHEGADA AO CLIENTE ou já entregue) e Descarregando (alguma nota em EM ENTREGA/COLETA, que vence), contando viagens, e cada um filtra o mapa como os cards; ao lado de Buscar entrega, MI (sem as entregas para a Companhia Docas do Estado de São Paulo e o Terminal CTNRS de Paranaguá) e ME (só elas) filtram as notas de todo o mapa (cards, estados, semanas e caminhões; os dois ou nenhum: tudo). Ao abrir o mapa, os dois vêm marcados; o desmarcado fica no endereço (`mi=0`, `me=0`). O mapa se atualiza sozinho (tempo real e a cada 2 minutos), sem botão de recarregar nem "Atualizado às"; a barra de cima só aparece com busca, MI/ME, AEs paradas ou o Relatório de Km. O botão de tela cheia, no canto do mapa, deixa só o card do mapa na tela inteira (a página vai para a tela cheia do navegador; sem ela, como no iPhone, ocupa a janela); o botão de novo ou [Esc] voltam. **Administração do Mapa** (`/mapa/admin`, botão de engrenagem no mapa, só para os administradores do sistema: acesso total em Administração → Usuários): uma matriz com os usuários ativos que têm acesso ao mapa e o que cada um vê nele — MI e ME, que restringem o mercado (com os dois, a pessoa vê tudo e tem as caixinhas MI e ME para filtrar; só com um, o mapa dela mostra só aquele mercado, sem caixinhas, e o endereço não muda isso; sem nenhum, vê tudo, sem caixinhas), Km percorrido, Km calculado, Km restante e Velocidade (cada um no balão), AEs paradas e notificações, e Relatório de Km; item não marcado não aparece (usuário novo só vê o mapa). Os itens ficam na grade de acessos do usuário (`mapa_mi`, `mapa_me`, `mapa_km_percorrido`, `mapa_km_calculado`, `mapa_km_restante`, `mapa_velocidade`, `mapa_paradas`, `mapa_chegadas`, `mapa_relatorio`; o campo Buscar entrega é de todos), fora da grade de Administração → Usuários, que os preserva ao gravar; cada mudança vai para a auditoria (migração 011: o Relatório de Km para quem tinha o km; 012: quem tinha "MI e ME" juntos fica com as duas caixinhas; 013: quem tinha o antigo "Km percorrido" fica com os três km e as AEs paradas) |
| — | Usuário pode ser cadastrado sem senha: no primeiro acesso, digita o login e cadastra a própria senha (duas vezes) |
| — | Apresentação guiada de cada tela na primeira visita (funções, atalhos, menus e o acesso do usuário), que volta pelo menu do usuário ou pela tecla F1 |
| — | Administração → Importar planilha aceita planilhas parecidas: menos colunas, outra ordem, cabeçalho fora da 1ª linha, abas sem nome de mês |
| 800/24 e +2 dias fixos nas fórmulas | Diária, franquia e alerta editáveis com vigência; a viagem usa o valor da data de chegada |
| Sem Chegada, Data/Hora Início mostrava 01/01/1900 | Fica vazia, e a viagem conta como "Sem diárias" |
| Importação gravava linha a linha | Transação única: ou entra tudo, ou nada muda |
| Um operador por vez | Vários usuários; uma alteração concorrente no mesmo campo é recusada, com aviso |
| CSV do rastreamento importado à mão (Ctrl+N) | O painel se preenche e se atualiza sozinho pela OpenTech, a cada consulta de 40 minutos, junto com o Mapa de Entregas; a importação de CSV (botão, janela e atalho) saiu |
| Botões de janela do Excel e Ctrl+M | Removidos (não existem no navegador) |
| — | Exportação .xlsx por mês ou ano, no mesmo layout A:AR |

## Estrutura

| Pasta | Conteúdo |
|---|---|
| `cmd/aslam` | Executável: servidor e comandos de administração |
| `internal/domain` | Mapa das 44 colunas (A:AR), regras de status, fórmulas, semanas ISO, formatação pt-BR |
| `internal/store` | SQLite, migrações, usuários, sessões, auditoria, parâmetros, backup |
| `internal/ops` | Edição, calculadora, regras de gravação das notas (`ImportarNotas`) e importação de DANFE |
| `internal/sincronia` | Painel pela OpenTech: notas novas e atualizadas a cada consulta do rastreio |
| `internal/danfe` | Texto do PDF (PDFium/WASM) e parser da DANFE |
| `internal/planilha` | Importação de planilhas (antiga ou parecida) e exportação .xlsx |
| `internal/web` | HTTP, sessão, CSRF, SSE, painel e dashboard |
| `web/` | Templates, `app.js`, htmx, fontes e o CSS gerado |
| `assets/app.css` | Entrada do Tailwind (`make css` gera `web/static/css/app.css`) |
| `deploy/` | Fly.io (`fly/`, `FLY.md`); VPS: systemd, Caddy (HTTPS), variáveis de ambiente, Litestream |
| `fly.toml`, `Dockerfile` | App e imagem do Fly.io |
| `internal/wms`, `web/wms`, `web/static/wms`, `assets/wms.css` | WMS de Expedição (/wms), com banco próprio; veja abaixo |
| `internal/escoltas`, `web/escoltas`, `web/static/escoltas`, `assets/escoltas.css` | Controle de Escoltas (/escoltas), com banco próprio; veja abaixo |
| `internal/clientes`, `internal/web/clientes.go`, `assets/clientes.css` | Administração → Clientes, com banco próprio; veja abaixo |
| `internal/averbacao`, `internal/relpdf`, `internal/xls`, `web/averbacao`, `web/static/averbacao`, `assets/averbacao.css` | Conferência da Averbação (/averbacao), sem banco; veja abaixo |
| `internal/opentech`, `internal/rastreio`, `internal/web/rastreio.go`, `internal/web/pausa.go` | Km das AEs pela OpenTech (rastreio.db) e no Mapa de Entregas, e a pausa das consultas; veja abaixo |

## Testes

```bash
make test                # go vet + go test ./...
```

O parser de DANFE foi validado com PDFs sintéticos. Antes de entrar em
produção, rode-o contra DANFEs reais e a migração contra a planilha de
produção (pasta `amostras/`, fora do git).

## Banco fiscal (fiscal.db)

Peso e data/hora de autorização de cada NF, CTe do frete (por nota), Valor Descarga, Valor Dif Descarga, CTe Diárias e CTe Frete Devolução (por linha do painel) ficam num banco próprio, `fiscal.db` (`ASLAM_FISCAL_DB`; padrão: na pasta do `aslam.db`), anexado (ATTACH) às conexões do banco principal: a mesma transação grava nos dois e as telas leem como antes.

- O **Documento** continua na linha do painel (vem da OpenTech) e é o elo: cada NF citada nele é uma nota do banco fiscal. A linha mostra a soma dos pesos (com aviso quando é parcial) e a autorização mais recente.
- A **DANFE** grava nota a nota (peso, autorização e a unidade emitente lida no PDF: Matupá, Nova Canaã do Norte ou Sinop).
- **Administração → Dados Fiscais** edita as notas e as entregas de cada mês; o **WMS** mostra as notas da AE da carga (colunas X e Y) e recebe o CTe do frete de cada nota de quem o administrador habilitar.
- Backup diário `fiscal-AAAAMMDD-HHMMSS.db`, réplica própria no Litestream e "Backup fiscal" na administração. Restaure junto com o `aslam.db`.

## Controle de Escoltas (/escoltas)

As escoltas solicitadas para as entregas no Rio de Janeiro, mês a mês (uma aba por mês na planilha de origem), num banco próprio: `escoltas.db` (`ASLAM_ESCOLTAS_DB`; no Fly, `/data/escoltas.db`, com réplica no Litestream e backup diário `escoltas-AAAAMMDD-HHMMSS.db`).

- **Situações:** Em trânsito → No cliente ⇄ No estacionamento (entre uma entrega e outra) → Finalizada; Reservada (nº SLC guardado sem dados) e Cancelada. Os indicadores contam as escoltas do mês por situação e somam o valor.
- **Viagem:** a AE do painel. Com ela, a tela mostra os documentos da viagem (linhas do painel) e um "Entregue" para cada um; com todos entregues, a escolta fica Finalizada (a data de finalização é a do dia, se estava vazia).
- **Viagens do painel:** a cada abertura (e recarga) da tela, as viagens (AE) do painel com alguma entrega com Estado destinatário RJ e Previsão de Início a partir de 22/10/2026 entram sozinhas: Em trânsito, com o próximo nº SLC, na competência da previsão de início, com motorista, placas (veículo/carreta) e unidade (cidade de origem). A viagem que já tem escolta só completa o que estiver vazio; cada viagem entra uma vez (tabela `viagens_painel`), mesmo que a escolta mude de viagem depois. O histórico assina "Painel (automático)".
- **Colunas:** Cliente e Entregas saíram da tela e do banco (migração 002): os documentos e as entregas vêm da viagem no painel.
- **Acesso:** tela "Controle de Escoltas" na grade de Administração → Usuários (Visualização consulta; Edição grava; Acesso total também reserva nº SLC). Nenhum modelo libera a tela: cada usuário é liberado na grade.
- **Importação:** `aslam escoltas importar-planilha -arquivo X.xlsx [-ano 2026] [-simular] [-substituir]`. A situação vem do que a planilha escreve no valor ("CHEGANDO", "FAZENDO ENTREGA" com o progresso "01°/05", "VAZIO", "CANCELADO" com o motivo). Backup: `aslam escoltas backup -destino X.db`.

## Clientes (Administração → Clientes)

O cadastro de clientes de vendas do mercado interno, num banco próprio: `clientes.db` (`ASLAM_CLIENTES_DB`; no Fly, `/data/clientes.db`, com réplica no Litestream e backup diário `clientes-AAAAMMDD-HHMMSS.db`; manual: `aslam clientes backup -destino X.db`). Cada CNPJ, sem o nome do cliente, com o **vendedor**, o **representante** e o **valor da descarga por tonelada**; cada alteração vai para o histórico do banco.

- **Importar notas fiscais:** o campo em destaque das DANFEs em PDF importa assim que elas são escolhidas, sem outro botão (o mesmo leitor da importação de DANFE do painel, um lote por vez). O CNPJ do destinatário é o que vem colado à data da emissão ("CNPJ/CPF · DATA DA EMISSÃO"; o do emitente e o do transportador não têm data ao lado); sem ele, o do bloco DESTINATÁRIO / REMETENTE, quando os valores vêm depois do título. Só vale com os dígitos verificadores certos. O CFOP da natureza da operação decide: entram as **vendas** no Brasil (5 ou 6 + 101 a 125 e 401 a 405) para pessoa jurídica. Na **venda com remessa** por conta e ordem, entra quem recebe a mercadoria (o destinatário da remessa, 5923/6923), não quem comprou (o da venda, 5118/5119/6118/6119). Ficam de fora a exportação (CFOP 7), a pessoa física, as transferências e outras operações e a própria empresa (raiz 06.088.741). A verificação dos CNPJs já cadastrados vem antes da janela: eles não entram de novo nem vão para a janela, e o aviso no fim da importação diz quantos e quais são (em amarelo, "Nenhum CNPJ novo", quando nenhum é novo; os ainda sem dados se completam em Editar).
- **Janela de cadastro:** só os CNPJs novos abrem numa janela para o vendedor, o representante e a descarga (R$/t). O que ficar em branco é completado depois, em Editar.
- **Tabela:** filtro em cada coluna, como o AutoFiltro de Dados completos (só esconde linhas na tela; fica na aba do navegador). Cada linha tem o botão Editar, que abre a janela do CNPJ.
- **Acesso:** tela "Clientes" na grade de Administração → Usuários. Visualização consulta; Acesso total importa e cadastra. O modelo Administrador e quem tinha acesso total a Usuários (migração 009) recebem acesso total.

## Painel pela OpenTech (sem CSV)

As notas do painel vêm da OpenTech (`internal/sincronia`), no lugar do CSV do rastreamento: a cada consulta do rastreio (40 em 40 minutos, das 05:00 às 19:00), **antes** das posições e do km do Mapa de Entregas, na mesma rodada. As colunas do portal e o método de cada uma estão em `docs/opentech-api.md` ("Painel de Entregas do portal").

- **Período:** as AEs com a previsão de início do 1º dia do mês anterior até 60 dias à frente, em andamento, aguardando início (inclusive as NOVAS) e concluídas; as canceladas ficam de fora (`sgrRelRelacaoAutorizacaoEmbarqueV2`, uma chamada). As notas com situação e previsão vêm do `sgrRelColetaEntregaListaEntregas` (uma chamada); a distância restante, do `sgrRetornaDocumentosReferenciaTempo` (uma chamada). Nota cancelada não entra.
- **Nota nova:** AE que o painel não tem, ou nota que ele ainda não tem, é detalhada no `sgrRetornaAEV3` (uma chamada por AE, até 150 por consulta; o resto fica para a próxima), que traz cidade/UF do destinatário e motorista. Entra com todos os campos e Revisada = 0, no mês da Previsão de início.
- **Chegada e saída:** `sgrRelColetaseEntregas`, **uma chamada por placa** (sem a placa, a OpenTech devolve as viagens de todos os clientes dela), a chamada mais lenta da consulta: de 24 a 53 s cada em produção (31/10/2026; um período menor não acelera). Por isso só vão as placas com nota que **já chegou ao cliente** na OpenTech (CHEGADA AO CLIENTE, EM ENTREGA/COLETA, ENTREGUE/COLETADO) e ainda não tem a chegada ou a saída no painel (sem contar a coluna alterada à mão; com a saída, a linha fica preservada): nota em viagem ainda não tem chegada a buscar. Nas AEs em andamento, toda nota assim; nas concluídas, a com a previsão de entrega de até 3 dias atrás e, na primeira consulta do dia (e na primeira depois de um reinício), até 15 dias. AE aguardando início não entra. As chamadas correm 4 de cada vez. Antes desse filtro (31/10/2026), eram cerca de 71 placas por consulta, uma de cada vez, e a atualização do painel levava de 30 a 36 minutos (a primeira do dia, 64). O relatório não traz o número da nota: vale a AE, o destinatário e a previsão (ou a única chegada do destinatário, se a nota é a única dele na AE).
- **Nota que o painel já tem:** as regras de sempre (`ops.ImportarNotas`): Início da viagem só preenche vazio; com Saída preenchida, a linha fica preservada; sem ela, Situação e Situação tempo atualizam e Chegada/Saída preenchem vazio. Nada mais da linha muda (a previsão de entrega, por exemplo, fica a do painel).
- **O que foi feito à mão fica:** a coluna que um usuário alterou no painel ou em Dados completos (Situação, Situação tempo, Início, Chegada, Saída; pela auditoria, `editar` e `editar_tabela`) não é sobrescrita, por exemplo a tratativa de ATRASADA para NO PRAZO; a nota excluída à mão (`excluir_tabela`) não volta; e a nota entregue no painel não volta a outra situação (a OpenTech às vezes volta a nota de uma AE concluída para PENDENTE).
- **Situação tempo entrega/tratativa:** nenhum método da OpenTech a devolve; é calculada pela regra do portal (conferida com o valor gravado no painel nas notas com chegada de fevereiro a julho: 3.241 de 3.243): com a chegada no cliente (a do painel, ou a da OpenTech; entregue sem chegada, a data realizada), até 30 minutos da previsão de entrega da OpenTech = NO PRAZO, antes = ADIANTADA, depois = ATRASADA; em viagem, previsão vencida = ATRASADA; a média que falta para chegar a tempo (distância restante ÷ horas até a previsão) acima de 25 km/h = POSSÍVEL ATRASO; senão, NO PRAZO.
- **Destinatário:** o nome vem como na OpenTech, com uma correção: "COMPANHIA DOCAS DO ESTADO DE SÃO APULO" (erro do cadastro de lá) vira "SÃO PAULO", para o MI/ME reconhecer o mercado externo.
- **Notificações do painel (sino, só acesso total):** a lista acumulada, como numa rede social, das consultas à OpenTech dos últimos 5 dias que incluíram ou atualizaram registros ("3 registros novos incluídos", "1 registro atualizado", "2 registros novos · 5 atualizados") ou em que a sincronização falhou; as consultas sem mudança não entram. O número no sino conta as que a pessoa ainda não viu e zera quando ela abre o sino; o que já foi visto vale **por pessoa**, em qualquer computador (tabela `notificacoes_vistas`, migração 014; as novas ficam destacadas enquanto o sino está aberto). Clicar numa notificação abre a janela com os registros daquela consulta (Novo ou Atualizado, AE, documento, destinatário, cidade/UF, situação, as colunas que mudaram e o mês no painel; o documento abre o painel no mês dele, já buscado), lidos da auditoria da sincronização entre o início dela e o início da consulta (gravado em cada consulta do `rastreio.db`, migrações 008 e 009). Ao fim de cada consulta, o tempo real (evento `consulta`) faz os sinos lerem de novo. No lugar do aviso de rodapé que a importação de CSV mostrava.
- **Notificações de chegada (sino do Mapa de Entregas, item "Notificações de chegada" da Administração do Mapa; migração 015: quem tinha "AEs paradas e notificações" começa com ele):** cada nota que chegou ao cliente nos últimos 5 dias pela sincronização (a chegada preenchida, ou a nota nova que já veio com ela; a chegada digitada à mão não conta), só dos mercados que a pessoa vê (MI/ME): "Nota 91161 chegou ao cliente", destinatário, cidade/UF, AE e a hora da chegada. Mesmo número e mesmo "visto por pessoa" do painel. Clicar numa notificação destaca a viagem no mapa como a busca pela AE (limpa o status e o estado escolhidos e abre o balão dela); se a viagem não está mais no mapa (entregue, fora do período ou de um mercado desmarcado), um aviso diz isso.
- **Aviso e auditoria:** a notificação da consulta do rastreio termina com "Painel: N nota(s) nova(s), M atualizada(s)"; cada alteração vai para a auditoria como "Painel · OpenTech" (`sincronizar_opentech`, usuário "OpenTech"). Sem a relação de AEs ou o relatório de entregas, o painel não é gravado naquela consulta ("a sincronização com a OpenTech falhou"); o rastreio segue. Detalhe, chegada ou distância que falham viram aviso no log.

## Rastreio: km das AEs (OpenTech)

Os km de cada viagem (AE) ficam num banco próprio: `rastreio.db` (`ASLAM_RASTREIO_DB`; no Fly, `/data/rastreio.db`, com réplica no Litestream e backup diário `rastreio-AAAAMMDD-HHMMSS.db`; manual: `aslam rastreio backup -destino X.db`). A API da OpenTech está resumida em `docs/opentech-api.md`.

- **Consulta:** de 40 em 40 minutos (`ASLAM_RASTREIO_MINUTOS`), só das 05:00 às 19:00, horário de Brasília (`ASLAM_RASTREIO_INICIO` e `ASLAM_RASTREIO_FIM`; fuso `ASLAM_TZ`), em horários fixos: 05:00, 05:40, 06:20... até 19:00 (22 por dia). Um reinício do servidor não repete nem pula horário; o horário perdido com o servidor parado roda assim que ele volta, se ainda estiver dentro da janela. Só roda com as credenciais da OpenTech no ambiente: `ASLAM_OPENTECH_USUARIO`, `ASLAM_OPENTECH_SENHA` e `ASLAM_OPENTECH_DOMINIO` (no Fly, como secrets); sem elas, o log diz "consulta à OpenTech desligada". Opcionais: `ASLAM_OPENTECH_URL` (padrão: produção), `ASLAM_OPENTECH_PAS` e `ASLAM_OPENTECH_CLIENTE` (padrão: o primeiro PAS do usuário e a primeira empresa dele). `aslam rastreio consultar` faz uma consulta na hora (fora da janela também).
- **Pausa (Administração → Dados completos e Dados Fiscais):** o seletor "Consultas OpenTech", como a chave de voltagem de um aparelho (ATIVA / PAUSA). Pausado, nenhuma consulta agendada roda, mesmo no horário dela, e a que está rodando é interrompida; o horário que passa fica pendente. Ao voltar para ATIVA, a pendente roda na hora (mesmo fora da janela); sem pendente, segue a grade. O estado fica no `rastreio.db` (tabela `pausa`, migração 007) e vale depois de um reinício. Só os administradores do sistema (acesso total em Usuários) mudam; quem abre as telas vê o seletor travado com o estado ("Pausadas desde DD/MM HH:MM por Fulano · uma consulta pendente"). Cada mudança vai para a auditoria ("Administração · Consultas OpenTech"). A consulta manual (`aslam rastreio consultar`) e a conferência do Relatório de Km não são pausadas.
- **Notificação do Windows:** ao fim de cada consulta agendada (também quando ela falha), o servidor manda o resumo pelo tempo real às abas abertas de quem tem o item "AEs paradas e notificações", e o navegador mostra a notificação do sistema (no Windows, a Central de Notificações): "Rastreio OpenTech · HH:MM", quantas AEs foram lidas, quantas com erro e as AEs com a Última posição sem atualização. Só aparece com o Aslam aberto em alguma aba (pode estar minimizado; o WMS não conta, ele tem tempo real próprio) e depois que a pessoa ativa em "Ativar notificações da OpenTech", no menu do usuário (o navegador pede a autorização uma vez; no mesmo item, desativa só naquele navegador). Com várias abas abertas, a notificação aparece uma vez; clicar nela abre o Mapa de Entregas.
- **AEs consultadas:** as viagens com AE da competência atual e da anterior que ainda não foram entregues; a AE entregue tem uma última leitura e é encerrada (a entregue antes de ser lida não é consultada). A AE do painel é o número da viagem na OpenTech (CDVIAG). Só são lidas as que estão **em andamento na OpenTech**: a lista sai da relação de AEs que a sincronização do painel acabou de pedir na mesma consulta (`sgrRelRelacaoAutorizacaoEmbarqueV2`, com a situação de cada AE; sem ela, numa chamada só com `flAndamento`; em 31/10/2026 as duas trouxeram as mesmas 74 AEs). A AE do painel fora da lista é conferida uma vez no `sgrRetornaAEV3` (o mesmo detalhe que a leitura usa: uma chamada por AE na consulta): concluída ou cancelada fica gravada (`situacoes`, migração 005) e não é mais lida nem conferida; nova (ainda não iniciada) é conferida de novo na próxima consulta; a que volta à lista é lida de novo. Sem a lista (erro da OpenTech), todas as do painel são lidas, como antes.
- **Em cada consulta:** para cada AE, o detalhe (`sgrRetornaAEV3`: o km percorrido e o cavalo, se o painel não tem a placa), a Última posição do cavalo (`sgrRetornaUltimaPosicaoVeiculo`: horário, latitude e longitude), as posições da viagem desde o último ponto usado (`sgrRelHistViagem`, o histórico da AE no período numa chamada só, com a velocidade e, com o parâmetro `Cidade`, o texto da posição em `DISTANCIA`, gravado em `leituras.referencia`; na primeira leitura, desde 12 h antes do início da viagem no painel, até 7 dias; o código do veículo vem do `sgrConsultaVeic` e fica guardado por placa); e, para todas, o km restante numa chamada (`sgrRetornaDocumentosReferenciaTempo`, a mesma resposta da sincronização). O `sgrRetornaPosicaoVeiculo` não serve para a trilha: devolve só uns 5 minutos de posições a partir da data pedida. A posição da frota (`sgrRetornaPosicaoFrota`) saiu em 31/10/2026: para este cliente a OpenTech sempre a devolveu vazia. O `sgrRetornaDocumentosReferenciaTempo` traz a hora e o texto da última posição (iguais aos do `sgrRetornaUltimaPosicaoVeiculo` e da trilha, conferido em 6 caminhões), mas não a latitude, a longitude nem a velocidade, e não vem para as AEs sem nota em andamento: não substitui as chamadas por caminhão.
- **Km percorrido:** o km da viagem como a OpenTech informa: o `vlKMPercorrido` do detalhe da AE (`sgrRetornaAEV3`, fora da documentação, em km com duas casas). É o mesmo valor do `sgrRetornaQuilometragemVeiculo` (em metros, somando as linhas da AE) arredondado a 10 m, conferido em 6 de 6 caminhões em 31/10/2026; aquele leva uns 4 s por caminhão (uns 5 minutos por consulta), o detalhe menos de 0,2 s. Sem o detalhe (erro da OpenTech), o km vem do `sgrRetornaQuilometragemVeiculo`, como antes.
- **Km calculado:** o km rodado no dia: o km percorrido menos o da primeira leitura do dia da AE que o teve (na primeira, zero); zera a cada dia. A trilha (`sgrRelHistViagem`) continua lida para a posição e a cidade de referência, mas não soma mais km.
- **Km restante:** o que falta até a próxima entrega (`sgrRetornaDocumentosReferenciaTempo`, uma chamada por consulta, a mesma resposta que a sincronização do painel usa): a nota ainda com distância a percorrer de previsão de entrega mais cedo. AE fora da lista (sem entrega em andamento) fica sem.
- **Última posição parada:** ao gravar a leitura, o horário da Última posição é comparado com o da leitura anterior da AE; igual, a leitura fica marcada (`ultima_parada`). Sem Última posição numa das duas, não há comparação.
- **Produção:** ligada em 30/10/2026 com as credenciais em secrets do Fly (`ASLAM_OPENTECH_URL` = ws2 de produção, usuário, senha, domínio, PAS e cliente); os nomes e a ordem dos parâmetros de todos os métodos usados foram conferidos no WSDL de produção. A migração 004 zerou o estado do cálculo depois da troca da trilha (as leituras ficaram).
- **Banco:** `consultas` (cada consulta, com o erro geral), `leituras` (uma por AE em cada consulta: km percorrido, km calculado do dia e km restante (migração 006: o km da OpenTech virou km percorrido, o calculado das leituras antigas foi refeito pela regra do dia e o trecho somado saiu), o último ponto da trilha, a Última posição com a marca de parada e o erro da AE; migração 002), `viagens` (o último ponto da trilha de cada AE) e `situacoes` (as AEs do painel concluídas ou canceladas na OpenTech, com o fim da viagem; migração 005).
- **Mapa de Entregas:** o balão de cada caminhão mostra "Km percorrido X km · Km calculado Y km · Km restante Z km · Velocidade V km/h (hora da leitura)" (a velocidade da posição mais recente da trilha, a mesma do Relatório de Km), só os que a pessoa tem marcados, ou "Km: ainda sem leitura da OpenTech"; sem o km percorrido na última leitura, vale o da última que o teve (o calculado, o da última do mesmo dia). Ao lado da busca de entrega, em "Posição sem atualização", o número em vermelho de cada AE **em trânsito** (Em viagem, com Possível atraso, ou Em atraso) cuja leitura mais recente ficou com a Última posição parada, em colunas que ocupam a largura livre da barra (quantas couberem por linha; a dica mostra o horário da posição); quem está no cliente fica de fora (lá o caminhão fica parado mesmo), assim como a viagem concluída na OpenTech; some quando a posição volta a mudar.
- **Relatório de Km (botão no Mapa de Entregas):** o relatório da extensão do Edge "Rastreio - Relatório de Km", com o km rodado da OpenTech no lugar do km restante e só pelo botão (nada automático). Baixa um PDF em A4 deitado (`relatorio-km-AAAAMMDD-HHMM.pdf`) com as AEs da última consulta gravada: AE, Placa veículo, Placa carreta, Motorista, Transportadora, Velocidade (a da posição mais recente da trilha, gravada em cada leitura; migração 003), Ignição, Próximo destinatário e Previsão de entrega (do painel) e Kms, que é quanto a AE rodou desde a primeira consulta do dia (km da OpenTech). Cores: linha vermelha com velocidade 0; Kms verde (negrito) com 50 km ou mais, amarelo abaixo; sem o que comparar (sem consulta anterior no dia, km sem mudança, ou velocidade 0 e menos de 5 km), Kms repete o km rodado total na cor da linha. Ao gerar, a situação de cada AE é conferida na OpenTech (`sgrRetornaAEV3`, que traz também a ignição; quatro por vez, até 45 s): a encerrada vai para "Viagens concluídas" no fim (só as encerradas no dia e ainda não listadas num relatório anterior de quem gera: cada uma sai uma vez por usuário; tabelas `relatorios` e `relatorio_concluidas`), a cancelada sai das duas listas, e a que a OpenTech não respondeu fica na lista principal (o PDF avisa quantas). Sem as credenciais da OpenTech, o relatório sai sem conferir a situação.
- **Acesso:** os itens "Km percorrido", "Km calculado", "Km restante" e "Velocidade" (cada um no balão; a Velocidade, item de 31/10/2026, começa desmarcada para todos), "AEs paradas e notificações" (as AEs com a Última posição parada e as notificações) e "Relatório de Km" do painel de Administração do Mapa (`/mapa/admin`), por usuário.

## Conferência da Averbação (/averbacao)

A planilha de averbação virada tela, **sem banco de dados**: confere se tudo o que foi faturado nas categorias foi averbado no seguro de transporte. Os relatórios enviados são lidos e conferidos na hora; os dados lidos vão e voltam assinados (HMAC) na própria página para recalcular e gerar o PDF, e somem ao sair da tela (a assinatura vale até o servidor reiniciar).

- **Arquivos (enviados juntos):** a apuração das notas de saída do ERP (.xlsx, o equivalente à aba DADOS) e os relatórios do ATM (.xls, um por unidade: "Relatório Analítico Geral com Valores e Cancelados por data de Embarque"), o equivalente à PLANILHA INFORMAÇÃO. Cada aba é reconhecida pelo cabeçalho; a planilha antiga com a aba de controle continua aceita. O ATM sai no formato do Excel 95 (BIFF5): `internal/xls` lê o .xls (BIFF5 e BIFF8) sem dependências.

- **Faturamento das categorias:** NF-e transmitidas das empresas 2 (Sinop), 3 (Matupá) e 6 (Nova Canaã), itens das categorias 65, 67, 90, 91, 205, 326, 327, 336, 340, 344, 350, 356, 357, 363, 376, 377, 396, 397, 399, 469, 508, 517, 520, 521, 544, 558, 562, 566, 622, 639, 650, 651, 656, 657, 658 e 660, com destino (UF) fora de MT (exportação entra; nas categorias 205, 327, 357, 376 e 622, o destino MT entra quando o destinatário é a VALE GRANDE INDUSTRIA E COMERCIO DE ALIMENTOS S/A), pela data de emissão. A regra fica em `internal/averbacao/regra.go`. A nota colada mais de uma vez no relatório conta uma vez; outras empresas ficam de fora.
- **Averbado com o ATM:** nos dias e unidades que o relatório cobre (o período "Embarque de … até …" e a unidade pelo CNPJ emissor), o averbado do dia é a soma do Valor Mercadoria das notas com embarque no dia; o Valor Container fica à parte (casco). As canceladas não contam; a leitura é conferida com os totais do próprio relatório ("Total Documentos", "Total Cancelados").
- **Conferência nota a nota (ATM):** cada nota do ERP é procurada entre as averbadas (unidade, série e número). Saem as notas das categorias **não averbadas**, as **averbadas fora das categorias** e as outras diferenças: averbada em outro dia (pesa na emissão e no embarque), emitida fora do período do relatório do ERP, fora do relatório do ERP, não transmitida no ERP, averbada mais de uma vez, por outro valor ou só com R$ 0,01 (DDR). A soma das ocorrências de um dia é a diferença dele.
- **Averbado sem o ATM:** o total de cada dia por unidade, digitado na tabela (ou da aba PLANILHA INFORMAÇÃO da planilha antiga). Na sobra (averbado a mais), a tela procura as notas fora das categorias do dia cuja soma é exatamente a sobra (prováveis averbações indevidas); na falta, as notas das categorias que somam a falta (prováveis não averbadas). Sem combinação exata, o dia vai para "diferenças sem notas que as expliquem".
- **Relatório:** indicadores, gráficos (faturamento × averbado por unidade; averbado fora das categorias por categoria), as listas de notas, as outras diferenças do ATM e a conferência por dia, na tela e em PDF (gerado no servidor por `internal/relpdf`, sem dependências).
- **Acesso:** tela "Conferência da Averbação" na grade de Administração → Usuários (Visualização faz tudo: não há o que gravar). Nenhum modelo libera a tela: cada usuário é liberado na grade.

## WMS de Expedição (/wms)

É a planilha `WMS_Frigorifico_Estrutura.xlsx` virada tela. Cada carga é um veículo ou carregamento (uma linha da aba CARGAS) e passa por 12 apontamentos, da chegada à saída. O WMS usa o login e o visual do Aslam, mas o banco e o código são separados:

- **Volume Previsto e Observações:** colunas AD e AE (22/10/2026), na tela logo depois do Transportador. O volume é o peso previsto em kg (decimal); as observações são texto livre de até 500 caracteres. A Logística preenche (o administrador muda em Permissões).
- **Colunas escondidas:** início e fim do embarque e os 4 documentos sanitários saíram da tela em 21/10/2026, mas os dados continuam no banco. Para trazê-los de volta, veja `docs/expensao-wms.md` (palavra-chave `expensao-wms`).
- **Saída da tela:** a carga sai do WMS quando tem a Saída registrada e todas as notas da AE têm CTe. Depois disso, só o administrador edita.
- **Faturamento com as notas fiscais:** o relógio do Faturamento (quem pode carimbar a coluna P) mostra o aviso "Importe as Notas Fiscais" por 3 segundos, sem botões ("Escolha as DANFEs em PDF do carregamento, para consulta e cálculo de descarga."), e abre na hora a escolha das DANFEs em PDF; cancelada a escolha, "Nenhum documento importado!". Com ao menos uma nota lida, o horário é carimbado; as notas vão para a tela principal (autorização, peso bruto e nº do pedido, como o Importar DANFE) e a descarga de cada nota é calculada: peso bruto em toneladas × o R$/t do cliente (Administração → Clientes), em centavos. O cliente da nota segue a regra de Clientes (na venda com remessa, quem recebe; exportação, transferência, pessoa física e própria empresa não têm descarga). A venda à ordem (CFOP 5118/5119/6118/6119) não é registrada no Faturamento: a descarga e o peso são os da remessa (5923/6923), que guarda o nº da venda (a linha da tela principal que cita só a venda recebe a remessa); o aviso cita as vendas à ordem deixadas de fora, e só com elas o Faturamento é recusado. O Cálculo da descarga mostra só os documentos importados com o registro atual do horário do Faturamento: refeito o Faturamento, o resultado é só o da nova importação; apagado o horário (correção do administrador), o cálculo deixa de existir até o próximo registro (migração fiscal 004, que também acertou os dados já gravados). Os valores já gravados na tela principal ficam. A resposta é a tabela CALCULO DESCARGA, compacta e no visual da planilha (título em azul, cabeçalho verde, corpo branco com grade preta, total em azul-claro e o R$ do valor em formato contábil; NFe, PESO (KG), R$/Ton, VALOR DESCARGA e o total; a largura acompanha o texto das colunas); a janela fecha pelo X do cabeçalho, sem botões no rodapé. Só as notas com valor de descarga viram linha: exportação, transferência, a que não é venda, a venda com remessa (a remessa entra) e a do cliente com R$/t 0 ficam de fora, e o peso total é o das linhas. O Valor Descarga de cada linha da tela principal passa a ser a soma das descargas das notas dela (a remessa entra pela venda que ela entrega). Cliente sem R$/t (sem cadastro em Clientes ou com a descarga em branco): o WMS não mostra resultado; abre a janela "Aguardando o cadastro do Valor de Descarga", que consulta o servidor a cada 4 segundos, e a tela principal de quem tem acesso total em Clientes abre a janela de cadastro de vendedor, representante e descarga (na hora, pelo tempo real, e ao abrir a tela). Gravado o R$/t de todos os clientes da carga, a tabela aparece no lugar da espera; com R$/t 0, a nota fica com R$ 0,00 na tela principal, fica fora da tabela e o WMS mostra "Sem Valor de Descarga!" (aviso na janela e no toast); sem nenhuma nota com valor, a janela mostra só o aviso. Fechada a espera, o cálculo fica no detalhe da carga (Faturamento → Cálculo da descarga), pela carga gravada em cada nota (migração fiscal 003). A nota que ainda não está na tela principal fica guardada (tabela `descargas` do banco fiscal, migração fiscal 002; o WMS não mostra essa espera) e é gravada quando aparece: logo depois de cada alteração do painel e a cada 10 minutos; passados 7 dias, é descartada (com auditoria).
- **Banco:** `wms.db` (`ASLAM_WMS_DB`). No Fly fica em `/data/wms.db`, com réplica própria no Litestream, e tem backup diário (`wms-AAAAMMDD-HHMMSS.db`) na pasta de backups. Nota fiscal (X) e CTe (Y) vêm do banco fiscal pela AE da carga.
- **Código:**

| Pasta | Conteúdo |
|---|---|
| `internal/wms` | Domínio: colunas A:AC, status (W), permanência (AA), metas, matriz de permissões, validações e indicadores do PAINEL |
| `internal/wms/banco` | SQLite do WMS: cargas, listas, parâmetros, permissões, usuários e log |
| `internal/wms/ops` | Regras de gravação: apontar, alterar, abrir e excluir carga, com log de cada tentativa |
| `internal/wms/planilha` | Importação da planilha (e geração do .xlsx no layout A:AC, hoje fora da tela) |
| `internal/wms/webui` | Rotas, telas e tempo real próprio (`/wms/eventos`) |
| `web/wms/templates`, `web/static/wms/wms.js`, `assets/wms.css` | Templates, script e estilos |

O servidor do Aslam só ganhou um ponto de extensão genérico (`internal/web/modulo.go`): o WMS registra as próprias rotas e o atalho no menu.

**Regras da planilha mantidas:**

| Regra | Como ficou |
|---|---|
| Status do veículo (W) | Mesma precedência da fórmula: vale o último marco preenchido, de 02 Aguardando chegada a 12 Saiu da unidade, com 09 (n/4) para a documentação sanitária |
| Permanência (AA) | Horas da chegada à saída, com 2 casas. Cada carimbo guarda a data, então a carga que vira a meia-noite ou passa de 24 h conta certo (a planilha usava `MOD`) |
| Horários por apontamento | Botão Apontar: hora do servidor, usuário e log. Ninguém digita horário; só o ADMIN corrige um horário já carimbado |
| Matriz por grupo (_PERMISSOES) | 8 grupos, colunas editáveis na administração. "Bloquear edição fora do grupo" = NÃO aceita a alteração e marca no log |
| Edição retroativa | Carga com data de carregamento mais antiga que o limite fica somente leitura (exceto ADMIN), menos a Saída: quem é habilitado nesse campo a registra, para a carga não ficar presa no painel |
| Modo manutenção | Os demais ficam em somente leitura e veem o motivo. O bloqueio se renova enquanto o WMS fica aberto com quem o iniciou e cai sozinho 15 min após o último sinal |
| _LOG | Toda alteração, apontamento, tentativa negada, parâmetro e cadastro. Nunca é editado |
| Validações | Unidade, Transportador e Motorista pela lista; datas a partir de 01/01/2024; NF e CTe inteiros ≥ 0; placas com 7 caracteres (antiga ou Mercosul) |
| PAINEL | A tela mostra só as cargas em andamento (sem Saída), de qualquer data; registrada a Saída, a carga sai da tela. Indicadores sobre o que está na tela: quantidade por status (02 a 10), no pátio agora, permanência média e maior até agora, acima da meta e documentação/SIF. Sem seletor de período e sem botão de exportação na tela |

**O que mudou de propósito:**

| Antes (planilha) | Agora |
|---|---|
| Login de rede no _PERMISSOES | Login do Aslam. O administrador do Aslam entra como ADMIN mesmo sem cadastro |
| Coautoria no SharePoint, até ~15 pessoas | Vários usuários ao mesmo tempo. Um campo alterado por outra pessoa enquanto a tela estava aberta é recusado, com aviso |
| Macro desfaz a alteração não autorizada | A gravação é recusada antes de acontecer, e a tentativa vai para o log como NEGADO |
| E-mail ao administrador em tentativa indevida | O parâmetro existe, mas o envio de e-mail não foi implementado (não há servidor de e-mail). As tentativas aparecem em Administração do WMS → Log, com contador das últimas 24 h |
| — | Novas proteções: nenhum carimbo antes da chegada; nenhum horário no futuro; abrir carga exige a coluna B (Logística ou ADMIN); excluir carga só ADMIN, e o log dela continua |

Comandos: `aslam wms backup -destino X.db` e `aslam wms importar-planilha -arquivo X.xlsx [-simular]`.
