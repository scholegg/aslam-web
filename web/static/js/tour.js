/* ═════════════════════════════════════════════════════════════
   APRESENTAÇÕES (tour guiado de cada tela)
   Na primeira visita a cada tela, escurece a página e destaca, um de cada
   vez, os botões, menus e áreas da tela, com um balão explicando a função
   e os atalhos. Os passos cujo alvo não está na tela (o nível de acesso
   esconde o botão, a tabela está vazia...) são pulados: cada usuário vê só
   o que pode usar. Ao concluir ou pular, o servidor guarda a apresentação
   como vista; ela volta pelo menu do usuário ("Apresentação desta tela")
   ou pela tecla F1.
   ═════════════════════════════════════════════════════════════ */
(function () {
    'use strict';

    const body = document.body;
    if (!body || body.dataset.tourVistos == null) return; // só logado
    const $ = (sel, root) => (root || document).querySelector(sel);
    const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
    const page = body.dataset.page || '';
    const csrfMeta = $('meta[name="csrf-token"]');
    const CSRF = csrfMeta ? csrfMeta.content : '';

    // Nível do usuário em cada tela ("painel=3;mapa=1") e o que cada nível
    // libera (Administração → Usuários), vindos do servidor.
    const grade = {};
    (body.dataset.acessos || '').split(';').forEach(p => {
        const [k, v] = p.split('=');
        if (k) grade[k] = Number(v) || 0;
    });
    const nivel = tela => grade[tela] || 0;
    let telas = {};
    try { telas = JSON.parse(($('#tourTelas') || {}).textContent || '{}') || {}; } catch (err) { telas = {}; }
    const NIVEIS = ['Sem acesso', 'Visualização', 'Edição', 'Acesso total'];

    // Passo de boas-vindas: o que é a tela e o acesso do usuário nela.
    function boasVindas(tela, titulo, texto) {
        return {
            titulo,
            texto: () => {
                const t = telas[tela] || {};
                let s = texto + '\n';
                s += 'Seu acesso nesta tela: ' + NIVEIS[nivel(tela)] + '.';
                if (t.ajuda) s += '\n' + t.ajuda;
                return s;
            },
        };
    }
    // Menu do usuário: lista o que ele tem (o menu já vem filtrado pelo acesso).
    const passoMenu = {
        alvo: '[data-menu-toggle]',
        titulo: 'Menu do usuário',
        texto: () => {
            const itens = $$('[data-menu-panel] a, [data-menu-panel] button')
                .map(el => el.textContent.replace('F1', '').replace(/\s+/g, ' ').trim()).filter(Boolean);
            return 'No ícone de pessoa ficam seu nome, o seu modelo de acesso e os atalhos para as telas liberadas para você:\n' +
                itens.join(' · ') + '.\nEm "Apresentação desta tela" (ou [F1]) você revê este tour quando quiser.';
        },
    };
    const passoFim = {
        titulo: 'Pronto!',
        texto: 'Esta apresentação não abre mais sozinha. Para rever, use "Apresentação desta tela" no menu do usuário ou a tecla [F1].',
    };

    // Usuários: abre o primeiro cartão que tem o alvo do passo (e fecha os outros).
    function abrirUsuarioCom(alvo) {
        const el = $(alvo);
        const d = el && el.closest('details.user-acc');
        if (!d) return;
        $$('details.user-acc[open]').forEach(x => { if (x !== d) x.open = false; });
        d.open = true;
    }

    // ── Roteiros ──
    // alvo: seletor do elemento destacado (o primeiro visível); sem alvo, o
    // balão fica no centro. se: condição extra. antes: preparo do passo.
    const ROTEIROS = {
        painel: [
            boasVindas('painel', 'Controle de Viagens',
                'Aqui ficam as viagens do mês: cada linha é um documento (nota) com AE, destinatário, motorista, placas, transportadora e previsão de entrega. A tela se atualiza sozinha quando alguém altera algo (● ao vivo).'),
            { alvo: '#stats', titulo: 'Cards de status',
                texto: 'Quantas viagens há em cada situação no mês. Clique num card para filtrar a lista por ela; clique de novo, ou em "Limpar filtros", para voltar.' },
            { alvo: '#statAlertCard', titulo: 'Alertas',
                texto: 'Viagens paradas no cliente há mais tempo que o limite de permanência. Clique para ver a lista dos alertas.' },
            { alvo: '#navHome', titulo: 'Início', texto: 'Volta ao filtro completo do mês (sem card, data ou busca).' },
            { alvo: '#navCalendar', titulo: 'Meses', texto: 'Escolhe a competência (mês) que a tabela mostra.' },
            { alvo: '#btnReports', titulo: 'Relatórios', se: () => nivel('relatorios') > 0,
                texto: 'Abre o painel analítico, com indicadores e gráficos das viagens.' },
            { alvo: '#btnMapa', titulo: 'Mapa de Entregas', texto: 'Abre o mapa com as viagens por estado e os caminhões em trânsito.' },
            { alvo: '#notifConsulta', titulo: 'Notificações das consultas', se: () => nivel('painel') >= 3,
                texto: 'Cada consulta à OpenTech que incluiu ou atualizou registros vira uma notificação, que fica aqui por 5 dias. O número conta as que você ainda não viu; clique numa notificação para ver os registros daquela consulta.' },
            { titulo: 'Viagens da OpenTech',
                texto: 'As viagens chegam sozinhas da OpenTech a cada 40 minutos, das 05:00 às 19:00: as AEs novas entram (inclusive as que ainda não começaram a viagem) e a situação, a chegada e a saída do cliente se atualizam. As canceladas não entram.' },
            { alvo: '#btnImportDanfe', titulo: 'Importar DANFE',
                texto: () => 'Lê os PDFs das notas (pode escolher vários) e grava, em cada nota, o peso, a data de emissão e a unidade emitente.' +
                    (nivel('admin_clientes') >= 3 ? ' Também faz o mesmo que o botão de Administração → Clientes: os CNPJs dos clientes das vendas no Brasil entram no cadastro, os já cadastrados são avisados, e a janela de vendedor, representante e descarga abre para os novos.' : '') },
            { alvo: '#filterDate', titulo: 'Prev. Entrega',
                texto: 'Filtra pela data de entrega (01/01/2026) ou pela semana de entrega (S32).' },
            { alvo: '#search', destaque: '.tsearch', titulo: 'Buscar',
                texto: 'Procura por destinatário, motorista, transportadora, documento ou AE enquanto você digita. O X limpa a busca.' },
            { alvo: '#tbody tr[data-id] .doc-eye-btn', titulo: 'Datas do documento',
                texto: () => 'Passe o mouse para ver as datas da viagem; clique para abrir peso, valor da descarga, R$/tonelada e a calculadora' +
                    (nivel('painel') >= 2 ? ', e para alterar a Previsão de Entrega enquanto o registro não foi revisado.' : '.') },
            { alvo: '#tbody tr[data-id] .doc-info-btn', titulo: 'Informações',
                texto: () => 'As observações do documento (o ícone fica marcado quando há alguma). ' +
                    (nivel('painel') >= 2 ? 'Clique para escrever ou alterar.' : 'Clique para ler.') },
            { alvo: '#tbody tr[data-id] .doc-return-btn', titulo: 'Devoluções',
                texto: 'A devolução do documento: informada, revendida ou entregue, com as observações.' },
            { alvo: '#tbody tr[data-id]', titulo: 'Linha selecionada',
                texto: () => 'Clique numa linha para selecioná-la.' +
                    (nivel('painel') >= 2 ? ' Com a linha selecionada, [Ctrl+Alt+D] abre os gastos com descarga do documento.' : ' Com a linha selecionada, [Ctrl+Alt+D] mostra os gastos com descarga do documento (só leitura).') +
                    (nivel('admin_dados') >= 2 || nivel('admin_fiscais') >= 2 ? ' [Ctrl+Alt+E] abre a edição de todos os dados da linha.' : '') +
                    (nivel('mapa') >= 1 ? ' [Ctrl+Alt+Q] mostra a viagem da linha no mapa, com o balão dela.' : '') +
                    ' [Ctrl+Alt+H] abre o cálculo de diárias do mês, com a linha selecionada pronta para ajustar.' +
                    ' [Ctrl+Alt+V], ou três cliques na linha, buscam a viagem dela: o número da AE entra no lugar do que estiver na busca.' },
            { titulo: 'Atalhos do painel',
                texto: () => (nivel('painel') >= 2 ? '[Ctrl+Alt+D] abre a descarga da linha selecionada.\n' : '[Ctrl+Alt+D] mostra a descarga da linha selecionada (só leitura).\n') +
                    (nivel('admin_dados') >= 2 || nivel('admin_fiscais') >= 2 ? '[Ctrl+Alt+E] abre a edição dos dados da linha selecionada: os campos de Dados completos (com a Previsão de Início) e as notas de Dados Fiscais.\n' : '') +
                    (nivel('mapa') >= 1 ? '[Ctrl+Alt+Q] mostra o mapa sobre o painel só com a viagem da linha selecionada, com o balão aberto (de novo, Esc ou clique fora do mapa: fecha).\n' : '') +
                    '[Ctrl+Alt+H] abre o cálculo de diárias: as diárias do mês e, na linha selecionada, o início da diária (dias), o valor da hora e as horas, que valem só nela; o botão Gerar mostra a planilha da linha para copiar.\n' +
                    '[Ctrl+Alt+V] (ou três cliques na linha) troca o que estiver na busca pelo número da viagem (AE) da linha selecionada.\n' +
                    '[Esc] fecha a janela aberta.\n[F1] abre esta apresentação.' },
            passoMenu,
            passoFim,
        ],

        mapa: [
            boasVindas('mapa', 'Mapa de Entregas',
                'As viagens do mês atual e as do mês anterior ainda abertas (saem quando estão entregues e concluídas na OpenTech), por estado de destino, com o status de cada AE e um caminhão para cada viagem ainda não entregue.'),
            { alvo: '.mpa-busca-g .tsearch', titulo: 'Buscar entrega',
                texto: 'Digite AE, placa, motorista, transportadora, cliente, nota ou cidade: os caminhões encontrados ficam em destaque e o balão de informações abre no primeiro. [Enter] e [Shift+Enter] (ou as setas) passam para o próximo e o anterior; [Esc] limpa.' },
            { alvo: '.mpa-merc', titulo: 'MI e ME',
                texto: 'MI é o mercado interno e ME o externo (as entregas para a Docas de São Paulo e o Terminal CTNRS de Paranaguá). Desmarcar uma caixinha tira aquele mercado do mapa; o mapa abre com as duas marcadas (tudo).' },
            { alvo: '.mpa-paradas-g', titulo: 'Posição sem atualização', se: () => nivel('mapa_paradas') > 0,
                texto: 'As AEs em trânsito cuja última posição na OpenTech não mudou desde a consulta anterior. Clique numa AE para destacar a viagem no mapa.' },
            { alvo: '.mpa-patio-g', titulo: 'Pátio Prodelog', se: () => nivel('mapa_patio') > 0,
                texto: 'As AEs da PRODELOG TRANSPORTES LTDA cuja posição na OpenTech é o pátio da Prodelog em Jundiaí/SP (atualizado a cada consulta). Clique numa AE para destacar a viagem no mapa.' },
            { alvo: '#notifChegadas', titulo: 'Chegadas ao cliente', se: () => nivel('mapa_chegadas') > 0,
                texto: 'Cada nota que chega ao cliente vira uma notificação, que fica aqui por 5 dias. O número conta as que você ainda não viu; clique numa notificação para destacar a viagem dela no mapa.' },
            { alvo: '.mpa-admin', titulo: 'Administração do Mapa',
                texto: 'Escolhe o que cada usuário com acesso ao mapa vê nesta tela: a busca, os mercados (MI e ME: com os dois, as caixinhas para filtrar; com um, só aquele mercado), o km percorrido e o Relatório de Km.' },
            { alvo: '.mpa-kpis', titulo: 'Indicadores',
                texto: 'As viagens por status (Possível atraso conta em Em viagem). Clique num indicador para recolorir o mapa e deixar só os caminhões daquele status; clique de novo para voltar. Em No cliente, Aguardando e Descarregando filtram as viagens no cliente; em Entregues, a pontualidade: no prazo e atrasadas.' },
            { alvo: '.mpa-palco', titulo: 'Mapa',
                texto: 'A cor de cada estado acompanha a quantidade de viagens. Clique num estado para aproximar; "Ver o Brasil" ou [Esc] voltam. O mapa se atualiza sozinho logo depois de cada consulta à OpenTech.' },
            { alvo: '.mpa-tela-cheia', titulo: 'Tela cheia',
                texto: 'Mostra só o mapa na tela inteira. Clique de novo ou [Esc] para voltar.' },
            { alvo: '.mpa-truck', titulo: 'Caminhão',
                texto: 'Uma viagem ainda não entregue, na última posição informada pela OpenTech (sem ela, na cidade de origem). Passe o mouse (ou toque) para ver AE, motorista, placa, carreta, a cidade de referência, notas, clientes e previsão de entrega. O balão vermelho mostra as diárias correndo de quem está parado no cliente há mais de 48 h.' },
            passoMenu,
            passoFim,
        ],

        relatorios: [
            boasVindas('relatorios', 'Relatórios',
                'O painel analítico das viagens: indicadores, gráficos e rankings do período e dos filtros escolhidos.'),
            { alvo: '.dsh .nav', titulo: 'Recortes',
                texto: 'Escolha a visão: geral, por situação, por mercado, Liberação de veículos ou Descargas e diárias. O número é a quantidade de viagens de cada recorte.' },
            { alvo: '.dsh .filters', titulo: 'Filtros',
                texto: 'Ano, meses (marque um ou vários), semana de embarque, transportadora, estado de destino e cidade de origem. Os gráficos se atualizam na hora.' },
            { alvo: '.dsh .btn-clear', titulo: 'Limpar filtros', texto: 'Volta ao ano inteiro, sem filtros.' },
            { alvo: '#dsh-kpis', titulo: 'Indicadores', texto: 'Os números principais do recorte escolhido.' },
            { alvo: '.dsh .chk-var', titulo: '% vs. mês anterior', texto: 'Mostra no rodapé de cada card a variação em relação ao mês anterior.' },
            { alvo: '.dsh [data-reload]', titulo: 'Recarregar', texto: 'Busca os dados de novo.' },
            { alvo: '.dsh [data-tour-abrir]', titulo: 'Apresentação', texto: 'Reveja este tour quando quiser, por aqui ou pela tecla [F1].' },
            { titulo: 'Pronto!', texto: 'Esta apresentação não abre mais sozinha. Para rever, use o botão de informação no topo ou a tecla [F1].' },
        ],

        wms: [
            boasVindas('wms', 'WMS Expedição',
                'Cada carga do frigorífico, da chegada do veículo à saída. Cada setor aponta os seus horários e a tela se atualiza sozinha para todos.'),
            { alvo: '#wms .app-head p', titulo: 'Seu grupo',
                texto: 'O seu grupo no WMS (e a unidade, quando há) decide quais colunas você edita e quais horários registra. Quem define é o administrador do WMS.' },
            { alvo: '#wmsEstado select[name="u"]', titulo: 'Unidade', texto: 'Mostra as cargas de uma unidade ou de todas.' },
            { alvo: '#wmsBusca', destaque: '.tsearch', titulo: 'Buscar',
                texto: 'Procura por placa, romaneio, cliente, motorista, transportador, NF, AE ou ID. Atalho: [/] leva o cursor para a busca.' },
            { alvo: '#wmsImprimir', titulo: 'Imprimir a programação',
                texto: 'Gera a programação de carregamentos em PDF, numa folha A4 deitada, no modelo da planilha da unidade: uma seção por tipo de carregamento e a das transferências, com o status e a última observação de cada carga, as observações do embarque e os pesos de referência no rodapé. Vale o que está na tela: unidade, aba, filtros e busca (todas as páginas).' },
            { alvo: '#wmsNovaBtn', titulo: 'Nova carga',
                texto: 'Só o PCP (e o administrador) abre carga. Abre uma carga nova com os dados da carga: unidade, datas, romaneio, pedidos, cliente(s), cidade/país destino, MI/ME (obrigatório), tipo de carregamento (obrigatório: a seção da programação impressa), peso pedido, peso máximo e as Observações do Embarque (as da unidade inicial) e, se a carga complementa o carregamento em outras unidades, os locais de carregamento (botão Incluir local de carregamento). O transporte fica no botão Transporte da carga, com a Mesa de Contratação. Marque Transferência quando a carga vai para outra unidade e escolha a unidade de destino: o recebimento aparece na hora na aba Recebimentos dela. A transferência sai só da unidade inicial: com a marca, o botão de incluir local some (e os locais já incluídos saem). Atalho: [Ctrl+Alt+N].' },
            { alvo: '#wmsAbas', titulo: 'Embarques e Recebimentos',
                texto: 'Embarques: as cargas a carregar na unidade. Recebimentos: as transferências que chegam a ela (a carga aberta como transferência em outra unidade), com os seus próprios horários e campos, como uma carga dos Embarques. O número de cada aba é o das cargas em andamento nela.' },
            { alvo: '.wms-kpis', titulo: 'Indicadores',
                texto: 'No pátio agora, permanência média e maior, acima da meta e documentação. Os cards clicáveis filtram a tabela.' },
            { alvo: '.wms-fluxo', titulo: 'Status do veículo',
                texto: 'Quantas cargas estão em cada etapa. Clique numa etapa para filtrar a tabela; "Limpar filtro" volta.' },
            { alvo: '.wms-legenda', titulo: 'Cores dos horários', texto: 'A cor de cada coluna de horário indica o setor que o aponta.' },
            { alvo: '.wms-table tbody .wms-cli', titulo: 'Cliente',
                texto: 'O(s) cliente(s) digitado(s) na Nova carga, ao lado do MI/ME (mercado interno ou externo). Clique para abrir a carga, com as notas, os locais de carregamento e o histórico de alterações.' },
            { alvo: '.wms-kpi.tone-pend', titulo: 'Pendentes de confirmação',
                texto: 'Na Nova carga, quem abre a carga só indica as unidades que completam o carregamento. A parte de cada unidade fica pendente até os usuários dela preencherem romaneio, pedidos, pesos e observações e confirmarem (botão Confirmar na linha ou no painel da carga). O card conta as pendentes da sua unidade (o administrador vê todas) e filtra a tabela com um clique; com a tela aberta, uma carga nova pendente avisa na hora. Só aparece para quem tem a Confirmação de carga na matriz de permissões (o PCP), que também é quem vê o botão Confirmar.' },
            { alvo: '.wms-table tbody .wms-local-tag', titulo: 'Locais de carregamento',
                texto: 'A carga que complementa o carregamento em outra unidade (até 2 locais além do inicial, cada um com romaneio, pedidos, peso pedido e peso máximo) mostra onde termina; nas colunas de peso, o total da carga fica embaixo do peso da unidade inicial. No filtro de cada unidade, a linha traz a parte dela. Os locais são incluídos na Nova carga, por quem edita o Romaneio; no painel da carga, são alterados ou removidos.' },
            { alvo: '.wms-table tbody [data-obs-tip]', titulo: 'Observações',
                texto: 'As observações de cada filial da carga (a unidade inicial e cada local de carregamento). Na linha fica a mais recente; passe o mouse (ou chegue pelo Tab) no ⓘ para ver todas, com quem escreveu e quando. Escreva a nova no campo e grave com [Enter]: cada uma fica guardada, nada é apagado nem trocado. Cada unidade vê e escreve só as suas (o administrador vê todas). No filtro da unidade de um local, a linha mostra e grava as daquela filial; no painel da carga, cada filial tem as suas.' },
            { alvo: '.wms-table tbody .wms-transp', titulo: 'Transporte',
                texto: 'Abre a janela do transporte da carga: container, placas, motorista, contato do motorista (ou do gestor imediato, em texto livre) e transportador, gravados juntos. Quem preenche é a Mesa de Contratação (e o administrador). Na tabela, o Container fica na coluna Veículo, ao lado da Placa Carreta. Também fica no painel da carga. Só aparece para quem altera algum desses dados.' },
            { alvo: '.wms-table tbody .wms-reg', titulo: 'Registrar horário',
                texto: 'Grava o horário agora, num clique (sem pergunta de confirmação). Só aparece para o grupo que aponta aquele horário, na ordem das etapas.' },
            { alvo: '.wms-table tbody [data-faturamento]', titulo: 'Faturamento com as notas fiscais',
                texto: 'O relógio do Faturamento pede as notas fiscais (DANFEs em PDF) da carga. Ao importá-las, o horário é registrado, as notas aparecem na coluna Nota fiscal e vão para a tela principal (autorização, peso e pedido), e a descarga de cada uma é calculada pelo R$/t do cliente. A tabela CALCULO DESCARGA mostra as notas com descarga e o total. Cliente sem o valor por tonelada: a tela espera o administrador cadastrar a descarga e mostra a tabela assim que ela chega; descarga 0 aparece como "Sem Valor de Descarga!". Fechada a espera, o cálculo fica no detalhe da carga.' },
            { alvo: '.wms-table tbody .wms-in', titulo: 'Edição na linha',
                texto: 'Os campos que o seu grupo edita ficam abertos na linha: o valor grava ao sair do campo ou com [Enter].' },
            { alvo: '.wms-table tbody .wms-cte', titulo: 'CTe do frete',
                texto: 'Importe os CTes do frete (DACTEs em PDF): cada um entra nas notas do Faturamento que ele cita, e o número aparece na coluna (também no CTe do frete da tela principal). O CTe que não cita nenhuma nota da carga é avisado e não é gravado. O botão some quando todas as notas têm CTe. Só para quem o administrador do WMS liberou.' },
            { alvo: '#wms a[href="/wms/admin"]', titulo: 'Administração do WMS',
                texto: 'Usuários, permissões, listas, parâmetros, log e importação do WMS.' },
            { alvo: '#wms .head-right a[href="/"]', titulo: 'Controle de Viagens', texto: 'Volta ao painel principal.' },
            { titulo: 'Atalhos do WMS',
                texto: '[/] leva o cursor para a busca.\n[Ctrl+Alt+N] abre uma carga nova (quando o seu grupo cria cargas).\n[Enter] grava o campo editado.\n[Esc] fecha a janela aberta.\n[F1] abre esta apresentação.' },
            passoMenu,
            passoFim,
        ],

        escoltas: [
            boasVindas('escoltas', 'Controle de Escoltas',
                'As escoltas solicitadas para as entregas no Rio de Janeiro, mês a mês: uma linha por nº SLC, com a situação, a viagem, o motorista, o agendamento e o valor. As viagens do painel com entrega no RJ entram sozinhas.'),
            { alvo: '#escMes', titulo: 'Mês', texto: 'Escolhe o mês (a aba da planilha). O número é a quantidade de escoltas.' },
            { alvo: '#escBusca', destaque: '.tsearch', titulo: 'Buscar',
                texto: 'Procura por nº SLC, viagem (AE), motorista, placa ou unidade, em todos os termos digitados.' },
            { alvo: '#escReservar', titulo: 'Reservar nº SLC',
                texto: 'Guarda os próximos números SLC como escoltas Reservadas, para preencher depois. Ao receber motorista ou placas, a reservada passa a Em trânsito.' },
            { alvo: '.esc-kpis', titulo: 'Indicadores',
                texto: 'Quantas escoltas do mês estão em cada situação e o valor somado. Clique numa situação para mostrar só ela; clique de novo (ou em "Limpar filtro") para voltar.' },
            { alvo: '.esc-table thead .dados-filtro', destaque: 'th', titulo: 'Filtro da coluna',
                texto: 'Cada cabeçalho tem um filtro, como no Excel: marque os valores que quer ver e aplique; dá para combinar várias colunas. "Limpar filtros das colunas" tira todos.' },
            { alvo: '.esc-table select.esc-sit', titulo: 'Situação',
                texto: 'Em trânsito → No cliente ⇄ No estacionamento (entre uma entrega e outra) → Finalizada. Também Reservada e Cancelada. Finalizada sem data de finalização ganha a data de hoje.' },
            { alvo: '.esc-table input[aria-label="Viagem (AE)"]', titulo: 'Viagem',
                texto: 'O número da viagem (AE) no painel principal. Com ele, o botão ao lado mostra quantos documentos da viagem já foram entregues e abre a lista. As viagens do painel com entrega no RJ (início previsto a partir de 22/10/2026) entram sozinhas, Em trânsito, com o próximo nº SLC, motorista, placas e unidade.' },
            { alvo: '.esc-table .esc-docs-btn', titulo: 'Documentos da viagem',
                texto: 'Abre os documentos da AE no painel, com destinatário, cidade e datas. Marque "Entregue" em cada um: com todos entregues, a escolta fica Finalizada.' },
            { alvo: '.esc-table tbody .esc-in', titulo: 'Edição na linha',
                texto: 'Os campos ficam abertos na linha: o valor grava ao sair do campo ou com [Enter]; [Esc] desfaz o que foi digitado. Datas como dd/mm/aaaa, hora como hh:mm.' },
            { titulo: 'Atalhos do Controle de Escoltas',
                texto: '[Enter] grava o campo editado.\n[Esc] desfaz a digitação do campo.\n[F1] abre esta apresentação.' },
            passoMenu,
            passoFim,
        ],

        averbacao: [
            boasVindas('averbacao', 'Conferência da Averbação',
                'Confere se tudo o que foi faturado nas categorias foi averbado no seguro de transporte e aponta as notas averbadas fora das categorias. Nada é gravado: a conferência é feita na hora, a partir dos relatórios enviados.'),
            { alvo: '#avbEnvio', titulo: 'Enviar os relatórios',
                texto: 'Em Notas do ERP, a apuração das notas de saída (.xlsx); em ATM, os relatórios do ATM com as notas averbadas (.xls, um por unidade). Com o ATM, a conferência sai nota a nota; sem ele, digite o averbado do dia. Depois de conferir, [F1] mostra esta apresentação com as partes do resultado.' },
            { alvo: '.avb-kpis', titulo: 'Indicadores',
                texto: 'O faturamento conferido, o averbado e a diferença; o averbado fora das categorias e o faturado não averbado; e, com o ATM, o casco (contêiner), averbado à parte.' },
            { alvo: '.avb-graficos', titulo: 'Gráficos',
                texto: 'Faturamento × averbado de cada unidade e, ao lado, as notas averbadas fora das categorias, somadas por categoria.' },
            { alvo: '.avb-listas', titulo: 'Notas apontadas',
                texto: 'As notas fora das categorias que foram averbadas e as notas das categorias sem averbação. Com o ATM, nota a nota; sem ele, as que somam exatamente a diferença do dia (marcadas como prováveis).' },
            { alvo: '.avb-outras', titulo: 'Outras diferenças',
                texto: 'Pelo ATM: notas averbadas em outro dia, emitidas fora do período do relatório do ERP, fora dele, não transmitidas, averbadas duas vezes ou por outro valor (DDR).' },
            { alvo: '.avb-table input.avb-in-av', titulo: 'Averbado do dia',
                texto: 'Nos dias sem o ATM, digite ou corrija o total averbado do dia: ao sair do campo (ou com [Enter]) a conferência é refeita. [Esc] desfaz a digitação.' },
            { alvo: '#avbPdf', titulo: 'Baixar PDF',
                texto: 'Gera o relatório com os gráficos, as notas apontadas e a conferência por dia, para imprimir ou enviar.' },
            { titulo: 'Atalhos da Conferência da Averbação',
                texto: '[Enter] refaz a conferência com o averbado digitado.\n[Esc] desfaz a digitação do campo.\n[F1] abre esta apresentação.' },
            passoMenu,
            passoFim,
        ],

        orcamento: [
            boasVindas('orcamento', 'Orçamento de Logística MI',
                'O orçamento das contas de logística de Matupá, Sinop e Nova Canaã, mês a mês, calculado a partir das premissas (produção, tarifas, mix por UF, frete de compra e verbas). Substitui a planilha da revisão.'),
            { alvo: '#orcRevisao', titulo: 'Revisão',
                texto: 'Cada revisão (RV maio, RV setembro...) tem as suas premissas e o seu mês de corte: até ele, valem os valores realizados; depois, os calculados. A revisão em rascunho aceita alterações; a fechada fica congelada.' },
            { alvo: '#orcAcoes', titulo: 'Menu Revisão',
                texto: 'Com acesso total: cria uma revisão (do zero ou copiando outra, com o orçamento anterior igual ao resultado da copiada), muda o nome, o mês de corte e a observação, importa a planilha .xlsx, fecha (congela os valores), reabre e exclui.' },
            { alvo: '#orcExportar', titulo: 'Exportar',
                texto: 'Premissas em .xlsx (é também o modelo da importação: preencha e importe de volta), a carga do ERP (conta, centro de custo, unidade e mês) e a base do BI de frete de venda.' },
            { alvo: '.orc-abas', titulo: 'Abas',
                texto: 'Resumo com os totais; nas abas de premissas, a produção, os parâmetros, as tarifas, o mix por UF, o frete de compra, as verbas, o orçamento anterior e o realizado. Checagens aponta o que falta preencher; Histórico mostra quem alterou o quê.' },
            { alvo: '.orc-kpis', titulo: 'Indicadores',
                texto: 'O total do período, o orçamento anterior e a diferença entre os dois, e as checagens pendentes. O período pode ser só os meses calculados (depois do corte) ou o ano.' },
            { alvo: '.orc-graf', titulo: 'Total por mês',
                texto: 'Barras vermelhas para os meses calculados, cinzas para os realizados; o traço claro é o orçamento anterior do mês. Passe o mouse para ver os valores.' },
            { alvo: 'table.orc-res', titulo: 'Contas por unidade',
                texto: 'Cada conta (com o centro de custo) e as unidades abaixo dela. Clique num valor de unidade para abrir a memória de cálculo: cada parcela, a fórmula com os números e os volumes do mês.' },
            { alvo: '#orcEd', titulo: 'Edição em lote',
                texto: 'Altere quantas células quiser (ou cole um bloco do Excel com [Ctrl+V]): elas ficam marcadas em amarelo até "Gravar alterações". Ou grava tudo, ou nada: as células com problema ficam em vermelho, com o motivo.' },
            { alvo: 'table.orc-grade', titulo: 'Grade de premissas',
                texto: 'Células brancas se editam; as cinzas são calculadas a partir delas. O "i" ao lado do nome explica o indicador. Os meses realizados ficam com o fundo mais escuro.' },
            { titulo: 'Atalhos do Orçamento',
                texto: '[Enter] / [↓] desce para a célula de baixo; [Shift+Enter] / [↑] sobe.\n[Esc] desfaz a célula.\n[Ctrl+S] grava as alterações.\n[F1] abre esta apresentação.' },
            passoMenu,
            passoFim,
        ],

        wms_admin: [
            { titulo: 'Administração do WMS', texto: 'As configurações do WMS. Só o administrador do WMS (acesso total na tela WMS) abre estas páginas.' },
            { alvo: 'nav[aria-label="Seções"]', titulo: 'Seções',
                texto: 'Usuários: grupo, unidade e liberação de CTe de cada um.\nPermissões: quais colunas cada grupo edita.\nListas: as opções dos campos.\nParâmetros: metas e regras.\nLog: tudo o que foi gravado ou negado.\nImportar planilha: traz cargas de uma planilha.\nBackup: baixa uma cópia do banco do WMS.' },
            { alvo: 'a.icon-btn[href="/wms"]', titulo: 'Voltar', texto: 'Volta para a tela do WMS.' },
            passoMenu,
            passoFim,
        ],

        admin: [
            { titulo: 'Administração',
                texto: 'As seções da Administração que você pode abrir aparecem no topo. Cada seção tem o seu nível de acesso, definido em Administração → Usuários.' },
            { alvo: 'nav[aria-label="Seções"]', titulo: 'Seções',
                texto: 'Usuários (cadastro e acessos), Acessos (quem está online), Parâmetros (valores com vigência), Auditoria (histórico de alterações), Dados completos (todas as colunas do mês) e Dados Fiscais (notas, pesos e CTe). Só as liberadas para você aparecem.' },
            { alvo: 'form[action="/admin/backup"] button', titulo: 'Backup',
                texto: 'Baixa uma cópia consistente do banco principal ("Backup") e do banco fiscal ("Backup fiscal").' },
            { alvo: 'a[href="/admin/migracao"]', titulo: 'Importar planilha', texto: 'Traz viagens de uma planilha .xlsx (do sistema antigo ou parecida).' },
            { alvo: '.glass a.icon-btn[title="Voltar"]', titulo: 'Voltar', texto: 'Volta para a sua tela inicial.' },
            passoMenu,
        ],

        admin_usuarios: [
            boasVindas('admin_usuarios', 'Usuários', 'O cadastro dos usuários e o que cada um acessa em cada tela.'),
            { alvo: 'form[action="/admin/usuarios"]', titulo: 'Novo usuário',
                texto: 'Login, nome, senha inicial e o modelo de acesso, que preenche a grade. Sem senha inicial, aparecem um código de convite (vale 30 minutos e uma única vez) e o endereço do cadastro, para passar ao usuário de forma reservada: a tela de entrada não mostra esse caminho.' },
            { alvo: 'details.user-acc > summary', titulo: 'Usuários',
                texto: 'Um por linha, com o modelo ("ajustado" quando a grade foi mudada), a situação e o último acesso. Clique para abrir.' },
            { alvo: 'details.user-acc .acesso-grade', titulo: 'Grade de acessos', antes: abrirUsuarioCom,
                texto: () => (nivel('admin_usuarios') >= 3
                    ? 'Uma caixa por tela: Sem acesso, Visualização, Edição ou Acesso total (só os níveis que a tela tem). Passe o mouse no nome da tela para ver o que cada nível libera.'
                    : 'O nível do usuário em cada tela. Passe o mouse no nome da tela para ver o que cada nível libera.') },
            { alvo: 'details.user-acc select[data-modelo]', titulo: 'Modelo', antes: abrirUsuarioCom,
                texto: 'Escolher um modelo preenche a grade de uma vez; depois ajuste tela a tela e clique em "Salvar acessos".' },
            { alvo: 'details.user-acc form[action$="/senha"]', titulo: 'Redefinir senha', antes: abrirUsuarioCom,
                texto: 'Grava uma senha provisória: o usuário troca no próximo acesso.' },
            { alvo: 'details.user-acc form[action$="/liberar"]', titulo: 'Liberar login', antes: abrirUsuarioCom,
                texto: '5 senhas erradas seguidas bloqueiam o login do usuário por 15 minutos, de qualquer computador. Liberar deixa ele entrar já. Cada senha errada e cada bloqueio ficam na Auditoria, com o IP.' },
            { alvo: 'details.user-acc form[action$="/convite"]', titulo: 'Código de convite', antes: abrirUsuarioCom,
                texto: 'Para o primeiro acesso ou a senha esquecida: gera um código que vale 30 minutos e uma única vez. Passe ao usuário, de forma reservada, o código e o endereço do cadastro que aparecem na tela (a tela de entrada não mostra esse caminho): lá, ele cadastra a senha nova com o login e o código. O código anterior deixa de valer; a senha atual vale até o código ser usado.' },
            { alvo: 'details.user-acc form[action$="/excluir"]', titulo: 'Excluir usuário', antes: abrirUsuarioCom,
                texto: 'Remove o usuário (pede confirmação). As sessões dele caem na hora, o cadastro do WMS é apagado e a auditoria continua com o nome. Ninguém exclui o próprio usuário.' },
            passoFim,
        ],

        admin_acessos: [
            boasVindas('admin_acessos', 'Acessos', 'Quem está usando o sistema agora e quem entrou hoje.'),
            { alvo: '#acessos .meta-box', destaque: '#acessos .grid', titulo: 'Resumo', texto: 'Online agora, quantos entraram hoje e quantos usuários estão ativos.' },
            { alvo: '#acessos table', titulo: 'Usuários',
                texto: 'Cada usuário com a situação (online ou não), a tela aberta agora, o último login e a última alteração que fez. A lista se atualiza sozinha a cada 30 segundos.' },
            passoFim,
        ],

        admin_parametros: [
            boasVindas('admin_parametros', 'Parâmetros', 'Os valores usados nas fórmulas (como a diária), cada um com vigência.'),
            { alvo: 'form[action="/admin/parametros"]', titulo: 'Nova vigência',
                texto: 'Novo valor, a data a partir da qual vale e uma observação. As viagens usam o valor vigente na data de Chegada no Cliente: um reajuste não muda viagens anteriores.' },
            { alvo: 'section.card-plain .data-table', titulo: 'Histórico',
                texto: () => 'As vigências gravadas, com quem gravou.' + (nivel('admin_parametros') >= 3 ? ' "Remover" apaga uma vigência (as viagens voltam a usar a anterior).' : '') },
            passoFim,
        ],

        admin_auditoria: [
            boasVindas('admin_auditoria', 'Auditoria', 'O histórico de tudo o que foi alterado no sistema, com o valor de antes e o de depois.'),
            { alvo: 'form[action="/admin/auditoria"]', titulo: 'Buscar', texto: 'Procure por documento, usuário, campo ou ação (ex.: 88607, Maria, importar_csv).' },
            { alvo: '.data-table', titulo: 'Alterações', texto: 'Quando, quem, o que mudou, o valor antigo e o novo.' },
            passoFim,
        ],

        admin_dados: [
            boasVindas('admin_dados', 'Dados completos', 'Todas as colunas (A:AR) das viagens do mês, como uma planilha.'),
            { alvo: '.dados-mes', destaque: 'section.card-plain', titulo: 'Mês',
                texto: () => 'Escolha o mês. O número é a quantidade de linhas.' + ($('#dados') ? '' : ' A apresentação continua quando a tabela do mês abrir.') },
            { alvo: 'a[href^="/exportar"]', titulo: 'Exportar .xlsx', texto: 'Baixa a planilha para a solicitação de diárias, com os filtros aplicados.' },
            { alvo: '.dados-filtro', titulo: 'Filtro da coluna',
                texto: 'Cada cabeçalho tem um filtro, como no Excel: marque os valores que quer ver. "Limpar filtros" tira todos.' },
            { alvo: '[data-acao="editar"]', titulo: 'Habilitar edição',
                texto: () => 'Libera a edição das células. Clique na célula e digite: [Enter] confirma e desce, [Tab] vai para a próxima coluna, [Shift+Enter] quebra a linha e [Esc] cancela. Colunas em itálico são calculadas; Previsão de Início e Início da Viagem vêm da importação e não são editadas. Em Previsão de Entrega, Chegada no Cliente e Saída do Cliente, digite só os números: as barras, o espaço e os dois-pontos entram sozinhos.\n' +
                    (nivel('admin_dados') >= 3 ? 'Em edição aparecem "Nova linha" e, em cada linha, os botões de duplicar e excluir. ' : '') +
                    'Nada vai para o banco até "Gravar alterações"; "Descartar" desfaz o que está pendente.' },
            { alvo: '[data-acao="nova"]', titulo: 'Nova linha',
                texto: 'Inclui uma linha. Em edição, cada linha também tem os botões de duplicar e excluir.' },
            { alvo: '[data-acao="adiantada"]', titulo: 'Adiantada→No prazo',
                texto: 'Troca ADIANTADA por NO PRAZO na Situação tempo entrega/tratativa de todas as linhas do mês (também as escondidas pelo filtro). As células ficam pendentes: confira e clique em "Gravar alterações".' },
            { alvo: '[data-acao="gravar"]', titulo: 'Gravar alterações', texto: 'Nada vai para o banco até você gravar. "Descartar" desfaz tudo o que está pendente.' },
            { alvo: '.dados-tabela th.ext', titulo: 'Colunas do WMS',
                texto: 'Vêm do WMS pela AE da linha: a correção grava no banco do WMS e vale para todas as linhas da mesma AE.' },
            passoFim,
        ],

        admin_fiscais: [
            boasVindas('admin_fiscais', 'Dados Fiscais', 'As notas de cada viagem, guardadas uma a uma: peso, emissão, unidade emitente e CTe.'),
            { alvo: '.dados-mes', destaque: 'section.card-plain', titulo: 'Mês',
                texto: () => 'Escolha o mês. O número é a quantidade de documentos.' + ($('#dados') ? '' : ' A apresentação continua quando a tabela do mês abrir.') },
            { alvo: '.seg-btn', destaque: '[role="tablist"]', titulo: 'Notas ou Entregas',
                texto: 'Notas: uma linha por nota. Entregas: uma linha por entrega do painel, com a soma das notas.' },
            { alvo: '.fiscal-resumo', titulo: 'Resumo', texto: 'Quantas notas há, quantas têm peso e CTe, e os avisos (sem unidade emitente, peso parcial).' },
            { alvo: '[data-acao="editar"]', titulo: 'Habilitar edição',
                texto: 'Corrige notas, pesos, emissão e CTe direto na tabela. Nada vai para o banco até "Gravar alterações".' },
            passoFim,
        ],

        admin_clientes: [
            boasVindas('admin_clientes', 'Clientes', 'O cadastro de clientes de vendas do mercado interno: cada CNPJ com o vendedor, o representante e a descarga por tonelada.'),
            { alvo: '#cliImportar', titulo: 'Importar notas fiscais',
                texto: 'Escolha as DANFEs em PDF no campo em destaque: a importação começa assim que você confirma. Os CNPJs dos destinatários das vendas no Brasil entram no cadastro (na venda com remessa, o de quem recebe a mercadoria), e abre a janela para o vendedor, o representante e a descarga dos novos.' },
            { alvo: '#cliTabela', titulo: 'Cadastro',
                texto: () => 'Os CNPJs com vendedor, representante e descarga (R$ por tonelada). A marca amarela indica os que ainda estão sem dados.' +
                    (nivel('admin_clientes') >= 3 ? ' "Editar" abre a janela de um CNPJ.' : '') },
            { alvo: '.cli-tabela thead .dados-filtro', destaque: 'th', titulo: 'Filtro da coluna',
                texto: 'Cada cabeçalho tem um filtro, como no Excel: marque os valores que quer ver e aplique; dá para combinar várias colunas. "(Vazias)" mostra os CNPJs sem o dado. "Limpar filtros" tira todos.' },
            passoFim,
        ],

        admin_migracao: [
            boasVindas('admin_migracao', 'Importar planilha', 'Traz viagens de uma planilha .xlsx, do sistema antigo ou parecida.'),
            { alvo: 'form[action^="/admin/migracao"] input[type="file"]', titulo: 'Planilha', texto: 'Escolha o arquivo .xlsx.' },
            { alvo: 'form[action^="/admin/migracao"] select[name="modo"]', titulo: 'Competência com dados',
                texto: 'O que fazer com um mês que já tem viagens: não mexer, substituir pelas da planilha ou acrescentar no fim.' },
            { alvo: 'form[action^="/admin/migracao"] input[name="simular"]', destaque: 'form[action^="/admin/migracao"] .check', titulo: 'Só simular',
                texto: 'Mostra o que seria importado sem gravar nada. Rode sempre primeiro como simulação.' },
            passoFim,
        ],
    };

    // Só abrem sozinhas quando a tela tem o que apresentar: Dados completos e
    // Dados Fiscais esperam a tabela do mês (antes, só há o seletor de meses).
    const PRONTA = {
        admin_dados: () => !!$('#dados'),
        admin_fiscais: () => !!$('#dados'),
    };

    // As apresentações da página (a da navegação da Administração vai junto
    // com a da seção).
    function chavesDaPagina() {
        if (page.indexOf('wms_admin_') === 0) return ['wms_admin'];
        if (page.indexOf('admin_') === 0) return ROTEIROS[page] ? ['admin', page] : ['admin'];
        return ROTEIROS[page] ? [page] : [];
    }
    const vistas = new Set((body.dataset.tourVistos || '').split(/\s+/).filter(Boolean));

    // ── Motor ──
    let tour = null; // { passos, i, chaves, el: {...} }

    function visivel(el) {
        if (!el || el.closest('[hidden]')) return false;
        const r = el.getBoundingClientRect();
        return r.width > 0 && r.height > 0 && getComputedStyle(el).visibility !== 'hidden';
    }
    function alvoDo(passo) {
        if (!passo.alvo) return null;
        const el = $$(passo.alvo).find(visivel);
        if (!el) return null;
        if (passo.destaque) {
            const d = el.closest(passo.destaque) || $(passo.destaque);
            if (d && visivel(d)) return d;
        }
        return el;
    }
    // O passo tem o que mostrar? Passo com preparo (antes) conta pelo
    // elemento existir; ao ser mostrado, o preparo o deixa visível.
    function disponivel(passo, preparar) {
        if (passo.se && !passo.se()) return false;
        if (!passo.alvo) return true;
        if (passo.antes) {
            if (!preparar) return !!$(passo.alvo);
            passo.antes(passo.alvo);
        }
        return !!alvoDo(passo);
    }

    // Texto do passo: parágrafos por linha; [tecla] vira <kbd>.
    function preencher(destino, texto) {
        destino.replaceChildren();
        String(texto).split('\n').forEach(linha => {
            const p = document.createElement('p');
            linha.split(/(\[[^\]]+\])/).forEach(parte => {
                if (/^\[[^\]]+\]$/.test(parte)) {
                    const k = document.createElement('kbd');
                    k.textContent = parte.slice(1, -1);
                    p.appendChild(k);
                } else if (parte) {
                    p.appendChild(document.createTextNode(parte));
                }
            });
            destino.appendChild(p);
        });
    }

    function montar() {
        const raiz = document.createElement('div');
        raiz.className = 'tour';
        raiz.innerHTML =
            '<div class="tour-veu"></div><div class="tour-foco"></div>' +
            '<div class="tour-balao" role="dialog" aria-modal="true" aria-labelledby="tourTitulo" tabindex="-1">' +
            '<div class="tour-cab"><span class="tour-passo"></span><button type="button" class="tour-x" data-tour="pular" aria-label="Fechar a apresentação" title="Fechar ([Esc])">×</button></div>' +
            '<h2 id="tourTitulo" class="tour-titulo"></h2><div class="tour-texto"></div>' +
            '<div class="tour-rodape"><button type="button" class="tour-pular" data-tour="pular">Pular apresentação</button>' +
            '<span class="tour-acoes"><button type="button" class="btn btn-sm" data-tour="anterior">Anterior</button>' +
            '<button type="button" class="btn btn-sm btn-accent" data-tour="proximo">Próximo</button></span></div></div>';
        raiz.addEventListener('click', e => {
            const b = e.target.closest('[data-tour]');
            if (!b) return;
            const acao = b.dataset.tour;
            if (acao === 'proximo') avancar(1);
            else if (acao === 'anterior') avancar(-1);
            else if (acao === 'pular') fechar();
        });
        document.body.appendChild(raiz);
        return {
            raiz, foco: $('.tour-foco', raiz), balao: $('.tour-balao', raiz), passo: $('.tour-passo', raiz),
            titulo: $('.tour-titulo', raiz), texto: $('.tour-texto', raiz),
            anterior: $('[data-tour="anterior"]', raiz), proximo: $('[data-tour="proximo"]', raiz),
        };
    }

    function iniciar(chaves) {
        if (tour) return;
        const passos = [];
        chaves.forEach(k => (ROTEIROS[k] || []).forEach(p => passos.push(p)));
        if (!passos.length) return;
        // Fecha menus abertos e a dica do mapa, se houver.
        $$('[data-menu-panel]').forEach(p => { p.hidden = true; });
        tour = { passos, chaves, i: -1, el: montar() };
        document.documentElement.classList.add('tour-aberto');
        avancar(1);
    }

    // Vai para o próximo (ou anterior) passo aplicável.
    function avancar(dir) {
        if (!tour) return;
        let i = tour.i + dir;
        while (i >= 0 && i < tour.passos.length && !disponivel(tour.passos[i], true)) i += dir;
        if (i >= tour.passos.length) { fechar(); return; }
        if (i < 0) return;
        tour.i = i;
        mostrar();
    }
    function temOutro(dir) {
        for (let i = tour.i + dir; i >= 0 && i < tour.passos.length; i += dir) {
            if (disponivel(tour.passos[i], false)) return true;
        }
        return false;
    }

    function mostrar() {
        const p = tour.passos[tour.i];
        const el = tour.el;
        const total = tour.passos.filter((x, i) => i === tour.i || disponivel(x, false));
        const n = total.indexOf(p) + 1;
        el.passo.textContent = (n > 0 ? n + ' de ' + total.length : '');
        el.titulo.textContent = p.titulo || '';
        preencher(el.texto, typeof p.texto === 'function' ? p.texto() : (p.texto || ''));
        el.anterior.hidden = !temOutro(-1);
        el.proximo.textContent = temOutro(1) ? 'Próximo' : 'Concluir';
        const alvo = alvoDo(p);
        if (alvo) {
            const r = alvo.getBoundingClientRect();
            if (r.top < 0 || r.bottom > innerHeight || r.left < 0 || r.right > innerWidth) {
                alvo.scrollIntoView({ block: 'center', inline: 'nearest' });
            }
        }
        posicionar();
        el.proximo.focus({ preventScroll: true });
    }

    // Destaque em volta do alvo e o balão ao lado (abaixo, acima, à direita,
    // à esquerda ou, sem espaço, no centro). Sem alvo, o balão vai ao centro.
    function posicionar() {
        if (!tour) return;
        const p = tour.passos[tour.i];
        const { raiz, foco, balao } = tour.el;
        const alvo = alvoDo(p);
        const m = 12, gap = 14;
        raiz.classList.toggle('centro', !alvo);
        if (!alvo) {
            balao.style.left = Math.max(m, (innerWidth - balao.offsetWidth) / 2) + 'px';
            balao.style.top = Math.max(m, (innerHeight - balao.offsetHeight) / 2) + 'px';
            return;
        }
        const r = alvo.getBoundingClientRect();
        const pad = 6;
        const fx = Math.max(4, r.left - pad), fy = Math.max(4, r.top - pad);
        const fw = Math.min(innerWidth - 4, r.right + pad) - fx, fh = Math.min(innerHeight - 4, r.bottom + pad) - fy;
        Object.assign(foco.style, { left: fx + 'px', top: fy + 'px', width: Math.max(0, fw) + 'px', height: Math.max(0, fh) + 'px' });
        const bw = balao.offsetWidth, bh = balao.offsetHeight;
        const cx = Math.min(Math.max(m, fx + fw / 2 - bw / 2), innerWidth - bw - m);
        const cy = Math.min(Math.max(m, fy + fh / 2 - bh / 2), innerHeight - bh - m);
        let left, top;
        if (fy + fh + gap + bh <= innerHeight - m) { left = cx; top = fy + fh + gap; }
        else if (fy - gap - bh >= m) { left = cx; top = fy - gap - bh; }
        else if (fx + fw + gap + bw <= innerWidth - m) { left = fx + fw + gap; top = cy; }
        else if (fx - gap - bw >= m) { left = fx - gap - bw; top = cy; }
        else { left = Math.max(m, (innerWidth - bw) / 2); top = innerHeight - bh - m; }
        balao.style.left = left + 'px';
        balao.style.top = top + 'px';
    }

    function fechar() {
        if (!tour) return;
        const { chaves, el } = tour;
        el.raiz.remove();
        document.documentElement.classList.remove('tour-aberto');
        tour = null;
        // Concluída ou pulada: não abre mais sozinha.
        const novas = chaves.filter(k => !vistas.has(k));
        novas.forEach(k => vistas.add(k));
        body.dataset.tourVistos = Array.from(vistas).join(' ');
        if (novas.length && CSRF) {
            const corpo = new URLSearchParams();
            novas.forEach(k => corpo.append('t', k));
            fetch('/apresentacoes', {
                method: 'POST', credentials: 'same-origin', body: corpo,
                headers: { 'X-CSRF-Token': CSRF, 'Content-Type': 'application/x-www-form-urlencoded' },
            }).catch(() => { /* sem rede: abre de novo na próxima visita */ });
        }
    }

    // Teclado: com a apresentação aberta, só ela responde.
    window.addEventListener('keydown', e => {
        if (e.key === 'F1') {
            e.preventDefault();
            e.stopImmediatePropagation();
            if (!tour) iniciar(chavesDaPagina());
            return;
        }
        if (!tour) return;
        if (e.key === 'Tab') {
            // O foco fica no balão.
            const bts = $$('button:not([hidden])', tour.el.balao);
            const i = bts.indexOf(document.activeElement);
            e.preventDefault();
            const prox = bts[(i + (e.shiftKey ? -1 : 1) + bts.length) % bts.length];
            if (prox) prox.focus();
            e.stopImmediatePropagation();
            return;
        }
        e.stopImmediatePropagation();
        if (e.key === 'Escape') { e.preventDefault(); fechar(); }
        else if (e.key === 'ArrowRight') { e.preventDefault(); avancar(1); }
        else if (e.key === 'ArrowLeft') { e.preventDefault(); avancar(-1); }
        else if (e.key === 'Enter' || e.key === ' ') {
            const b = document.activeElement && document.activeElement.closest && document.activeElement.closest('.tour [data-tour]');
            e.preventDefault();
            if (b) b.click(); else avancar(1);
        } else e.preventDefault();
    }, true);

    let quadro = 0;
    const reposicionar = () => {
        if (!tour || quadro) return;
        quadro = requestAnimationFrame(() => { quadro = 0; posicionar(); });
    };
    window.addEventListener('resize', reposicionar);
    window.addEventListener('scroll', reposicionar, true);

    // Menu do usuário (e o botão dos Relatórios): "Apresentação desta tela".
    const chaves = chavesDaPagina();
    $$('[data-tour-abrir]').forEach(b => { b.hidden = !chaves.length; });
    document.addEventListener('click', e => {
        const b = e.target.closest && e.target.closest('[data-tour-abrir]');
        if (!b) return;
        e.preventDefault();
        $$('[data-menu-panel]').forEach(p => { p.hidden = true; });
        iniciar(chaves);
    });

    // Primeira visita: abre sozinha (sem janela aberta por cima da tela).
    const pendentes = chaves.filter(k => !vistas.has(k) && (!PRONTA[k] || PRONTA[k]()));
    if (pendentes.length) {
        const abrir = () => {
            if (tour || $('#modais > .overlay, .overlay:not([hidden])')) return;
            iniciar(pendentes);
        };
        if (document.readyState === 'complete') setTimeout(abrir, 700);
        else window.addEventListener('load', () => setTimeout(abrir, 700));
    }
})();
