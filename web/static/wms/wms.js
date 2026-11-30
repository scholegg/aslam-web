// ─────────────────────────────────────────────────────────────
//  WMS EXPEDIÇÃO — comportamento da tela /wms
//
//  O app.js do Aslam já cuida de CSRF, toast, pilha de modais e menu.
//  Aqui fica só o que é do WMS: filtros, apontamento com confirmação,
//  painel da carga, tempo real próprio (/wms/eventos) linha a linha,
//  permanência contada na tela e o sinal do modo manutenção.
//  Sem eval e sem script inline (CSP script-src 'self').
// ─────────────────────────────────────────────────────────────
(function () {
    'use strict';

    const $ = (sel, root) => (root || document).querySelector(sel);
    const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
    const page = document.body.dataset.page || '';

    function debounce(fn, ms) {
        let t = null;
        return function () { clearTimeout(t); t = setTimeout(fn, ms); };
    }

    function toast(msg, tipo) { if (window.showToast) window.showToast(msg, tipo); }

    // Confirmações dos formulários htmx do WMS (excluir carga, remover
    // local): o evento htmx:confirm segura a requisição até a resposta do
    // usuário. Os botões de horário (Registrar) gravam direto, sem pergunta
    // (29/11/2026).
    document.addEventListener('htmx:confirm', e => {
        const elt = e.detail.elt;
        if (!elt || !elt.closest) return;
        const cf = elt.closest('[data-wms-confirm]');
        const pergunta = cf ? cf.dataset.wmsConfirm : '';
        if (!pergunta) return;
        e.preventDefault();
        if (window.confirm(pergunta)) e.detail.issueRequest(true);
    });

    // Formulários de administração com confirmação simples.
    document.addEventListener('submit', e => {
        const f = e.target.closest && e.target.closest('form[data-confirm]');
        if (f && page.indexOf('wms_admin') === 0 && !window.confirm(f.dataset.confirm)) e.preventDefault();
    }, true);

    function initTela() {
        const raiz = $('#wms');
        const form = $('#wmsEstado');
        if (!raiz || !form) return;
        const campo = n => form.elements[n];

        // Recarga não atropela quem está digitando numa célula: espera sair do campo.
        let pendente = false;
        function digitando() {
            const a = document.activeElement;
            return a && a.classList && a.classList.contains('wms-in') && $('#wmsCorpo').contains(a);
        }
        function recarregar() {
            if (digitando()) { pendente = true; return; }
            pendente = false;
            window.htmx.trigger(form, 'recarregar');
        }
        document.addEventListener('focusout', () => setTimeout(() => {
            if (pendente && !digitando()) recarregar();
            if (adiadas.size && !digitando()) { const ids = Array.from(adiadas); adiadas.clear(); ids.forEach(trocarLinha); }
        }, 50));

        // Recarga automática da lista (carga nova, volta à aba, ação no painel
        // da carga): mantém a rolagem onde estava. Filtro, busca e página
        // escolhidos pelo usuário recarregam do topo, como sempre.
        let recargaAuto = false, posicao = null;
        function recarregarMantendo() { recargaAuto = true; recarregar(); }
        const recarregarLogo = debounce(recarregarMantendo, 350);
        document.addEventListener('htmx:beforeSwap', e => {
            if (!e.detail.target || e.detail.target.id !== 'wmsCorpo') return;
            const sc = $('#wmsCorpo .tscroll');
            posicao = recargaAuto && sc ? { l: sc.scrollLeft, t: sc.scrollTop, r: raiz.scrollTop } : null;
            recargaAuto = false;
        });
        document.addEventListener('htmx:afterSwap', e => {
            if (!e.detail.target || e.detail.target.id !== 'wmsCorpo') return;
            const sc = $('#wmsCorpo .tscroll');
            if (posicao && sc) { sc.scrollLeft = posicao.l; sc.scrollTop = posicao.t; raiz.scrollTop = posicao.r; }
            posicao = null;
            ajustarRelogio();
        });

        // ── Tempo real linha a linha ──
        // Alteração de outra pessoa: só as linhas dessas cargas são trocadas,
        // e o foco, a rolagem e o que está sendo digitado ficam como estão.
        // A linha em que alguém está digitando espera sair do campo.
        const adiadas = new Set();
        const estadoQuery = () => new URLSearchParams(new FormData(form)).toString();
        function editandoLinha(tr) {
            const a = document.activeElement;
            return !!(a && tr.contains(a) && /^(INPUT|SELECT|TEXTAREA)$/.test(a.tagName));
        }
        // O que a linha mostra (sem o destaque e a contagem da permanência,
        // que a tela atualiza sozinha).
        function conteudoLinha(tr) {
            const c = tr.cloneNode(true);
            c.classList.remove('wms-atualizada');
            $$('[data-chegada]', c).forEach(el => { el.textContent = ''; });
            return c.outerHTML;
        }
        function trocarLinha(id) {
            const tr = $('#wmsCorpo tr[data-id="' + id + '"]');
            if (!tr) return false;
            if (editandoLinha(tr)) { adiadas.add(id); return true; }
            const antes = conteudoLinha(tr);
            window.htmx.ajax('GET', '/wms/cargas/' + id + '/linha?' + estadoQuery(), { target: tr, swap: 'outerHTML' }).then(() => {
                const nova = $('#wmsCorpo tr[data-id="' + id + '"]');
                // Só destaca quando algum dado da linha mudou de fato.
                if (!nova || conteudoLinha(nova) === antes) return;
                nova.classList.add('wms-atualizada');
                setTimeout(() => nova.classList.remove('wms-atualizada'), 2500);
                contarPermanencia();
            });
            return true;
        }
        // Indicadores, contagem e horário, sem tocar na tabela. Se a contagem
        // mudou por causa de carga que não está na tela (carga nova), a lista
        // é recarregada mantendo a posição.
        let foraDaTela = false;
        function atualizarResumo() {
            const tot = $('#wmsTotal');
            const antes = tot ? tot.textContent : '';
            const verificar = foraDaTela;
            foraDaTela = false;
            window.htmx.ajax('GET', '/wms/resumo?' + estadoQuery(), { target: '#wmsResumo', swap: 'innerHTML' }).then(() => {
                ajustarRelogio();
                const depois = $('#wmsTotal');
                if (verificar && depois && depois.textContent !== antes) recarregarMantendo();
            });
        }
        const atualizarResumoLogo = debounce(atualizarResumo, 300);

        // Locais pendentes de confirmação: o card (só para quem confirma)
        // aumentou com a tela aberta (carga nova com esta unidade, aberta por
        // outra pessoa): avisa na hora.
        let pendAntes = null;
        function conferirPendentes() {
            const el = $('[data-pend-n]');
            if (!el) { pendAntes = null; return; }
            const n = Number(el.dataset.pendN) || 0;
            if (pendAntes !== null && n > pendAntes) {
                toast(n - pendAntes === 1 ? 'Nova carga com local pendente de confirmação: veja o card Pendentes de confirmação.'
                    : (n - pendAntes) + ' novas cargas com local pendente de confirmação: veja o card Pendentes de confirmação.', 'warning');
            }
            pendAntes = n;
        }
        conferirPendentes();
        document.body.addEventListener('htmx:afterSwap', conferirPendentes);

        // Permanência no pátio contada na própria tela, pelo relógio do
        // servidor, sem recarregar a tabela.
        let difRelogio = 0;
        function ajustarRelogio() {
            const r = $('#wmsRelogio');
            if (r && r.dataset.agora) difRelogio = Number(r.dataset.agora) - Date.now();
        }
        function contarPermanencia() {
            const r = $('#wmsRelogio');
            const meta = r ? Number(r.dataset.meta) || 0 : 0;
            const agora = Date.now() + difRelogio;
            $$('#wmsCorpo .wms-perm.agora[data-chegada]').forEach(sp => {
                const h = (agora - Number(sp.dataset.chegada)) / 3600000;
                if (!(h >= 0)) return;
                sp.textContent = h.toLocaleString('pt-BR', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
                const alta = meta > 0 && h > meta;
                sp.classList.toggle('alta', alta);
                const tr = sp.closest('tr');
                if (tr) tr.classList.toggle('row-alert', alta);
            });
        }

        function aplicar(mudancas, manterPagina) {
            Object.keys(mudancas).forEach(k => { if (campo(k)) campo(k).value = mudancas[k]; });
            if (!manterPagina) campo('p').value = '1';
            recargaAuto = false; // filtro escolhido pelo usuário: lista do topo
            recarregar();
        }

        // Imprimir (30/11/2026): a programação de carregamentos em PDF, com
        // as cargas da tela (o estado do formulário, sem a página).
        const imp = $('#wmsImprimir');
        if (imp) imp.addEventListener('click', () => {
            const ps = new URLSearchParams(new FormData(form));
            ps.delete('p');
            window.open('/wms/imprimir?' + ps.toString(), '_blank', 'noopener');
        });

        // Unidade
        form.addEventListener('change', e => {
            if (e.target.name === 'u') aplicar({});
        });

        // Busca
        const busca = $('#wmsBusca');
        const limpar = $('#wmsBuscaLimpar');
        const buscar = debounce(() => aplicar({}), 300);
        busca.addEventListener('input', () => { limpar.classList.toggle('show', !!busca.value); buscar(); });
        limpar.addEventListener('click', () => { busca.value = ''; limpar.classList.remove('show'); aplicar({}); busca.focus(); });
        form.addEventListener('submit', e => e.preventDefault());

        // Corpo: status, foco, paginação, apontar e abrir carga
        const corpo = $('#wmsCorpo');
        corpo.addEventListener('click', e => {
            const st = e.target.closest('[data-st]');
            if (st) {
                const atual = campo('st').value;
                aplicar({ st: atual === st.dataset.st ? '' : st.dataset.st, f: '' });
                return;
            }
            // Só os botões das abas: o <html> também tem data-aba (a aba do
            // navegador, do tempo real) e pegaria todo clique no corpo.
            const aba = e.target.closest('.wms-aba[data-aba]');
            if (aba) {
                if (campo('a').value !== aba.dataset.aba) aplicar({ a: aba.dataset.aba, st: '', f: '' });
                return;
            }
            const foco = e.target.closest('[data-foco]');
            if (foco) {
                aplicar({ f: campo('f').value === foco.dataset.foco ? '' : foco.dataset.foco, st: '' });
                return;
            }
            if (e.target.closest('[data-limpar]')) { aplicar({ st: '', f: '' }); return; }
            const pg = e.target.closest('[data-pag]');
            if (pg) { campo('p').value = pg.dataset.pag; recarregar(); return; }

            const ab = e.target.closest('[data-abrir]');
            if (ab) { abrir(ab.dataset.abrir); return; }

            // Administrador: clicar no horário registrado abre a correção na célula.
            const corr = e.target.closest('[data-corrigir]');
            if (corr) {
                const f = corr.nextElementSibling;
                if (!f) return;
                corr.hidden = true;
                f.hidden = false;
                const inp = f.querySelector('input[name=valor]');
                inp.focus();
                inp.select();
            }
        });

        // Correção do horário: Escape ou sair sem mudar volta a mostrar a hora.
        corpo.addEventListener('focusout', e => {
            const f = e.target.closest && e.target.closest('form.wms-corr');
            if (!f) return;
            setTimeout(() => {
                if (!f.isConnected || f.contains(document.activeElement)) return;
                const inp = f.querySelector('input[name=valor]');
                if (inp.value === inp.defaultValue) { f.hidden = true; if (f.previousElementSibling) f.previousElementSibling.hidden = false; }
            }, 0);
        });

        // Enter num campo da linha grava (dispara o change) em vez de enviar a página.
        corpo.addEventListener('submit', e => {
            const f = e.target.closest('form.wms-cel');
            if (!f) return;
            e.preventDefault();
            const inp = f.querySelector('[name=valor]');
            if (inp) inp.blur();
        });
        corpo.addEventListener('keydown', e => {
            if (e.key !== 'Escape') return;
            const inp = e.target.closest && e.target.closest('.wms-in');
            if (!inp) return;
            e.stopPropagation();
            inp.value = inp.defaultValue;
            inp.blur();
        });

        // Gravação recusada (permissão, conflito, valor inválido): o campo volta ao valor gravado.
        document.addEventListener('htmx:responseError', e => {
            const f = e.detail.elt && e.detail.elt.closest && e.detail.elt.closest('form.wms-cel');
            if (f) f.reset();
        });

        function abrir(id) {
            window.htmx.ajax('GET', '/wms/cargas/' + id, { target: '#modais', swap: 'beforeend' });
        }

        document.addEventListener('wms-recarregar', recarregarLogo);
        document.addEventListener('wms-resumo', atualizarResumoLogo);
        // CTe importado: o painel da carga aberto mostra as notas de novo e a
        // linha volta com os números (e sem o botão, com todas as notas).
        document.addEventListener('wms-cte', e => {
            const id = e.detail && (e.detail.value || e.detail);
            if (!id) return;
            const ov = $('#modais > .overlay[data-modal="wmsCarga"][data-carga="' + id + '"]');
            if (ov) { ov.remove(); abrir(id); }
            if (!trocarLinha(id)) recarregarLogo();
        });
        // Transporte gravado na janela: o painel da carga aberto mostra os
        // dados de novo e a linha é trocada (esta aba não recebe o próprio
        // tempo real).
        // Nova carga: incluir (até data-max) e tirar locais de carregamento.
        function numerarLocais(box) {
            const itens = $$('[data-local]', box);
            itens.forEach((el, i) => { const n = $('[data-local-n]', el); if (n) n.textContent = 'Local ' + (i + 2); });
            const b = $('[data-local-incluir]', box);
            if (b) b.hidden = itens.length >= Number(box.dataset.max || 2);
        }
        document.addEventListener('click', e => {
            const inc = e.target.closest('[data-local-incluir]');
            if (inc) {
                const box = inc.closest('[data-locais]');
                const lista = box && $('[data-locais-lista]', box);
                const modelo = box && $('template[data-local-modelo]', box);
                if (!lista || !modelo || $$('[data-local]', box).length >= Number(box.dataset.max || 2)) return;
                lista.appendChild(modelo.content.cloneNode(true));
                numerarLocais(box);
                const sel = $$('[data-local] select', lista).pop();
                if (sel) sel.focus();
                return;
            }
            const rem = e.target.closest('[data-local-remover]');
            if (rem) {
                const box = rem.closest('[data-locais]');
                rem.closest('[data-local]').remove();
                if (box) numerarLocais(box);
            }
        });

        // Nova carga: a marca de Transferência mostra a unidade de destino
        // (obrigatória com a marca) e some com os locais de carregamento
        // complementares (a transferência sai só da unidade inicial): os já
        // incluídos são tirados.
        document.addEventListener('change', e => {
            const flag = e.target.closest && e.target.closest('[data-transf-flag]');
            if (!flag) return;
            const box = flag.closest('[data-transf]');
            const dest = box && $('[data-transf-dest]', box);
            const sel = dest && $('select', dest);
            if (!dest || !sel) return;
            dest.hidden = !flag.checked;
            sel.disabled = !flag.checked;
            sel.required = flag.checked;
            if (flag.checked) sel.focus(); else sel.value = '';
            const form = flag.closest('form');
            const locais = form && $('[data-locais]', form);
            if (locais) {
                if (flag.checked) $$('[data-local]', locais).forEach(el => el.remove());
                locais.hidden = flag.checked;
                numerarLocais(locais);
            }
        });

        // Local de carregamento gravado ou removido: o mesmo que o Transporte.
        document.addEventListener('wms-carga', e => {
            const id = e.detail && (e.detail.value || e.detail);
            if (!id) return;
            const ov = $('#modais > .overlay[data-modal="wmsCarga"][data-carga="' + id + '"]');
            if (ov) { ov.remove(); abrir(id); }
            if (!trocarLinha(id)) recarregarLogo();
        });
        document.addEventListener('wms-transporte', e => {
            const id = e.detail && (e.detail.value || e.detail);
            if (!id) return;
            const ov = $('#modais > .overlay[data-modal="wmsCarga"][data-carga="' + id + '"]');
            if (ov) { ov.remove(); abrir(id); }
            if (!trocarLinha(id)) recarregarLogo();
        });
        document.addEventListener('wms-abrir', e => {
            const id = e.detail && (e.detail.value || e.detail);
            if (id) setTimeout(() => abrir(id), 60);
        });

        // Atalhos: Ctrl+Alt+N nova carga; / foca a busca; Escape fecha o painel.
        document.addEventListener('keydown', e => {
            const digitando = e.target && /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName);
            if (e.ctrlKey && e.altKey && (e.key === 'n' || e.key === 'N')) {
                const b = $('#wmsNovaBtn');
                if (b) { e.preventDefault(); b.click(); }
            } else if (e.key === '/' && !digitando && !$('#modais > .overlay')) {
                e.preventDefault();
                busca.focus();
            } else if (e.key === 'Escape') {
                const ovs = $$('#modais > .overlay');
                const topo = ovs[ovs.length - 1];
                if (topo) { const x = $('[data-close]', topo); if (x) x.click(); }
            }
        });

        // Tempo real só do WMS.
        const status = $('#liveStatus');
        if (window.EventSource) {
            const aba = document.documentElement.dataset.aba || '';
            const es = new EventSource('/wms/eventos?aba=' + encodeURIComponent(aba));
            es.addEventListener('open', () => { if (status) { status.textContent = '● ao vivo'; status.style.color = ''; } });
            es.addEventListener('error', () => { if (status) { status.textContent = '○ reconectando…'; status.style.color = '#F59E0B'; } });
            es.addEventListener('wms', ev => {
                let d;
                try { d = JSON.parse(ev.data); } catch (err) { return; }
                if (d.propria) return; // esta aba já se atualizou (inclusive o CTe importado)
                if (d.tipo !== 'notas') avisarPainel(d);
                const ids = d.cargas || [];
                if (!ids.length) { recarregarLogo(); return; } // mudança geral (importação, cadastros)
                ids.forEach(id => { if (!trocarLinha(id)) foraDaTela = true; });
                atualizarResumoLogo();
            });
        }

        // Painel aberto de uma carga alterada por outra pessoa.
        function avisarPainel(d) {
            const ov = $('#modais > .overlay[data-modal="wmsCarga"]');
            if (!ov || !d.cargas || d.cargas.indexOf(Number(ov.dataset.carga)) < 0) return;
            const w = $('[data-stale]', ov);
            if (!w) return;
            w.textContent = 'Esta carga foi alterada por ' + (d.por || 'outra pessoa') + ' às ' + d.em + '. ';
            const b = document.createElement('button');
            b.type = 'button';
            b.className = 'btn btn-sm ml-2';
            b.textContent = 'Recarregar';
            b.addEventListener('click', () => { ov.remove(); abrir(ov.dataset.carga); });
            w.appendChild(b);
            w.hidden = false;
        }

        // Permanência: contada na tela a cada 30 s. Indicadores "agora"
        // (média, maior, acima da meta): só o resumo, a cada minuto.
        ajustarRelogio();
        setInterval(contarPermanencia, 30000);
        setInterval(() => { if (!document.hidden) atualizarResumo(); }, 60000);
        document.addEventListener('visibilitychange', () => { if (!document.hidden) recarregarLogo(); });

        // Manutenção iniciada por este administrador: a tela renova o bloqueio.
        if (raiz.dataset.sinal) iniciarSinal(Number(raiz.dataset.intervalo) || 45);
    }

    function iniciarSinal(seg) {
        const csrf = ($('meta[name="csrf-token"]') || {}).content || '';
        const enviar = () => fetch('/wms/manutencao/sinal', { method: 'POST', headers: { 'X-CSRF-Token': csrf } })
            .then(r => r.text()).then(t => { if (t === 'livre') toast('A manutenção não está mais ativa.', 'warning'); })
            .catch(() => {});
        enviar();
        setInterval(enviar, Math.max(10, seg) * 1000);
    }

    // ── Faturamento com as notas fiscais ──
    // O relógio do Faturamento mostra o aviso "Importe as Notas Fiscais" por
    // 3 segundos (sem botões) e, no mesmo clique, abre a escolha das DANFEs.
    // Escolhidas, vão para /wms/faturamento: com ao menos uma nota lida, o
    // horário é registrado e volta a tabela CALCULO DESCARGA. Cancelada a
    // escolha: "Nenhum documento importado!".
    function initFaturamento() {
        const form = $('#wmsFaturamento');
        const inp = form && $('input[type=file]', form);
        const tpl = $('#wmsFatAvisoTpl');
        if (!inp || !tpl) return;
        let carga = '', tempoAviso = null;
        const enviando = () => form.classList.contains('htmx-request');
        function fecharAviso() {
            clearTimeout(tempoAviso);
            $$('#modais > .overlay[data-modal="wmsFatAviso"]').forEach(o => o.remove());
        }
        function abrirAviso() {
            fecharAviso();
            $('#modais').appendChild(tpl.content.firstElementChild.cloneNode(true));
            tempoAviso = setTimeout(fecharAviso, 3000);
        }
        function escolher() {
            if (enviando()) { toast('As notas fiscais ainda estão sendo lidas. Aguarde.', 'warning'); return; }
            inp.value = '';
            inp.click();
        }
        document.addEventListener('click', e => {
            const b = e.target.closest('[data-faturamento]');
            if (b) {
                e.preventDefault();
                carga = b.dataset.faturamento;
                abrirAviso();
                escolher();
            }
        });
        const nenhum = () => toast('Nenhum documento importado!', 'warning');
        inp.addEventListener('cancel', nenhum);
        inp.addEventListener('change', () => {
            if (!inp.files || !inp.files.length) { nenhum(); return; }
            if (!carga) return;
            fecharAviso();
            toast('Lendo ' + inp.files.length + ' nota(s) fiscal(is)…');
            window.htmx.ajax('POST', '/wms/faturamento?carga=' + encodeURIComponent(carga),
                { source: form, target: '#modais', swap: 'beforeend' });
        });
        form.addEventListener('htmx:afterRequest', () => { inp.value = ''; });
    }

    // ── Balão das observações (ⓘ da coluna Observações) ──
    // Como o ⓘ do painel principal: abre com o ponteiro sobre o botão, ou com
    // o foco que chegou a ele pelo Tab; some quando o ponteiro ou o foco saem.
    // O clique abre a carga (o balão fecha e só volta depois que o ponteiro sai).
    function initObsTip() {
        const tip = document.createElement('div');
        tip.className = 'doc-tip doc-tip-info wms-obs-tip';
        tip.setAttribute('role', 'tooltip');
        tip.setAttribute('aria-hidden', 'true');
        document.body.appendChild(tip);
        const botao = t => (t && t.closest) ? t.closest('#wmsCorpo [data-obs-tip]') : null;
        let anc = null, porFoco = false, tab = false, bloq = null;
        function mostrar(b, foco) {
            if (b === bloq) return;
            porFoco = !!foco;
            if (anc === b) return;
            const tpl = $('template.wms-obs-tpl', b.closest('td'));
            if (!tpl) return;
            anc = b;
            tip.innerHTML = '';
            tip.appendChild(tpl.content.cloneNode(true));
            tip.setAttribute('aria-hidden', 'false');
            const M = 10;
            tip.style.visibility = 'hidden';
            tip.classList.add('show');
            const r = b.getBoundingClientRect(), s = tip.getBoundingClientRect();
            let top = r.bottom + 8, left = r.left + r.width / 2 - s.width / 2;
            if (top + s.height > window.innerHeight - M) top = r.top - s.height - 8;
            left = Math.max(M, Math.min(left, window.innerWidth - s.width - M));
            tip.style.top = Math.max(M, top) + 'px';
            tip.style.left = left + 'px';
            tip.style.visibility = '';
        }
        function esconder() {
            anc = null;
            porFoco = false;
            tip.classList.remove('show');
            tip.setAttribute('aria-hidden', 'true');
        }
        document.addEventListener('keydown', e => { tab = e.key === 'Tab'; }, true);
        document.addEventListener('pointerdown', () => { tab = false; }, true);
        document.addEventListener('mouseover', e => { const b = botao(e.target); if (b) mostrar(b, false); });
        document.addEventListener('mouseout', e => {
            const b = botao(e.target);
            if (!b || (e.relatedTarget && b.contains(e.relatedTarget))) return;
            if (b === bloq) bloq = null;
            esconder();
        });
        document.addEventListener('mousemove', e => {
            if (bloq && !bloq.contains(e.target)) bloq = null;
            if (anc && !porFoco && !(anc.isConnected && anc.contains(e.target))) esconder();
        });
        document.addEventListener('focusin', e => {
            const b = botao(e.target);
            if (b && tab) mostrar(b, true);
            else if (porFoco) esconder();
        });
        document.addEventListener('focusout', e => { if (porFoco && e.target === anc) esconder(); });
        document.addEventListener('click', e => { const b = botao(e.target); if (b) { esconder(); bloq = b; } }, true);
        window.addEventListener('blur', esconder);
        document.addEventListener('visibilitychange', esconder);
        window.addEventListener('resize', esconder);
        document.addEventListener('scroll', esconder, true);
        document.addEventListener('htmx:beforeSwap', esconder);
    }

    // ── CTe do frete (DACTE em PDF) ──
    // O botão da coluna Número CTe (ou do painel da carga) abre a escolha dos
    // PDFs, que vão para /wms/cte: o CTe entra nas notas do Faturamento que
    // ele cita; a linha volta com os números e o botão some quando todas as
    // notas têm CTe.
    function initCte() {
        const form = $('#wmsCte');
        const inp = form && $('input[type=file]', form);
        if (!inp) return;
        let carga = '';
        const enviando = () => form.classList.contains('htmx-request');
        document.addEventListener('click', e => {
            const b = e.target.closest('[data-cte]');
            if (!b) return;
            e.preventDefault();
            if (enviando()) { toast('Os CTes ainda estão sendo lidos. Aguarde.', 'warning'); return; }
            carga = b.dataset.cte;
            inp.value = '';
            inp.click();
        });
        inp.addEventListener('cancel', () => toast('Nenhum CTe importado.', 'warning'));
        inp.addEventListener('change', () => {
            if (!inp.files || !inp.files.length) { toast('Nenhum CTe importado.', 'warning'); return; }
            if (!carga) return;
            toast('Lendo ' + inp.files.length + ' CTe(s)…');
            window.htmx.ajax('POST', '/wms/cte?carga=' + encodeURIComponent(carga), { source: form, swap: 'none' });
        });
        form.addEventListener('htmx:afterRequest', () => { inp.value = ''; });
    }

    document.addEventListener('DOMContentLoaded', () => {
        if (page === 'wms') { initTela(); initFaturamento(); initCte(); initObsTip(); }
        if (page.indexOf('wms_admin') === 0) {
            const box = document.querySelector('[data-sinal-admin]');
            if (box) iniciarSinal(Number(box.dataset.sinalAdmin) || 45);
        }
    });
})();
