// ─────────────────────────────────────────────────────────────
//  ASLAM WEB — comportamento do navegador
//
//  O servidor renderiza tudo (htmx). Aqui fica só o que é da tela:
//  pilha de modais, atalhos, tooltip, paginação adaptativa, estado
//  do painel de alertas (que nunca vai ao banco), calculadora
//  ao vivo, tempo real (SSE) e os controles do dashboard.
//  Sem eval e sem script inline: a CSP é script-src 'self'.
// ─────────────────────────────────────────────────────────────
(function () {
    'use strict';

    const $ = (sel, root) => (root || document).querySelector(sel);
    const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
    const page = document.body.dataset.page || '';

    // ── Identidade da aba e CSRF em toda requisição do htmx ──
    const CLIENT_ID = (window.crypto && crypto.randomUUID) ? crypto.randomUUID() : String(Date.now()) + Math.random();
    document.documentElement.dataset.aba = CLIENT_ID; // o tempo real dos módulos (WMS) usa o mesmo ID
    const csrfMeta = $('meta[name="csrf-token"]');
    const CSRF = csrfMeta ? csrfMeta.content : '';

    document.addEventListener('htmx:configRequest', e => {
        e.detail.headers['X-Client-Id'] = CLIENT_ID;
        if (CSRF) e.detail.headers['X-CSRF-Token'] = CSRF;
    });

    // Upload sem htmx manda o token na URL do POST (?csrf=): ele sai do
    // endereço exibido e do histórico assim que a página de resultado abre.
    if (/[?&]csrf=/.test(location.search) && window.URL && history.replaceState) {
        const u = new URL(location.href);
        u.searchParams.delete('csrf');
        history.replaceState(history.state, '', u.pathname + u.search + u.hash);
    }

    function ajax(method, url, opts) {
        return window.htmx.ajax(method, url, Object.assign({ source: document.body }, opts || {}));
    }

    // ── Operação em andamento ──
    let pending = 0;
    document.addEventListener('htmx:beforeRequest', () => { pending++; document.body.classList.add('is-busy'); });
    document.addEventListener('htmx:afterRequest', () => {
        pending = Math.max(0, pending - 1);
        if (!pending) document.body.classList.remove('is-busy');
    });
    document.addEventListener('htmx:sendError', () => showToast('Sem conexão com o servidor. Verifique a rede e tente de novo.', 'danger'));
    document.addEventListener('htmx:responseError', e => {
        // Erros com mensagem chegam pelo HX-Trigger (toast). Sem ele, aviso genérico.
        const xhr = e.detail.xhr;
        if (xhr && !xhr.getResponseHeader('HX-Trigger') && xhr.status !== 401) {
            showToast('Não foi possível concluir a ação (HTTP ' + xhr.status + ').', 'danger');
        }
    });

    // ─────────────────────────────────────────────────────────
    //  TOAST
    // ─────────────────────────────────────────────────────────
    let toastTimer = null;
    function showToast(msg, type) {
        const el = $('#toast');
        const text = $('#toastText');
        if (!el || !text) { console.log(msg); return; }
        el.className = 'toast show' + (type ? ' ' + type : '');
        text.textContent = msg;
        clearTimeout(toastTimer);
        toastTimer = setTimeout(() => el.classList.remove('show'), msg && msg.length > 160 ? 9000 : 3500);
    }
    window.showToast = showToast;
    document.addEventListener('toast', e => showToast(e.detail.msg, e.detail.type));

    // DANFE: o que não foi gravado vai ao console, como no painel antigo.
    document.addEventListener('danfe-detalhes', e => {
        const r = e.detail || {};
        if (r.camposNaoLidos && r.camposNaoLidos.length) console.warn('DANFE — campos não lidos:', r.camposNaoLidos);
        if (r.linhasIncompletas && r.linhasIncompletas.length) console.warn('DANFE — linhas com soma parcial, pedido ausente ou peso duplicado:', r.linhasIncompletas);
        if (r.paresColapsados && r.paresColapsados.length) console.info('DANFE — pares venda/remessa colapsados:', r.paresColapsados);
        if (r.documentosSemLinha && r.documentosSemLinha.length) console.warn('DANFE — NFs sem linha correspondente:', r.documentosSemLinha);
        if (r.notasAmbiguas && r.notasAmbiguas.length) console.warn('DANFE — NFs não gravadas (mais de uma viagem possível, viagem encerrada ou outra unidade emitente):', r.notasAmbiguas);
        if (r.desfeitas && r.desfeitas.length) console.info('DANFE — gravação indevida desfeita (viagem encerrada antes da nota):', r.desfeitas);
        if (r.arquivosComErro && r.arquivosComErro.length) console.warn('DANFE — PDFs que não puderam ser lidos:', r.arquivosComErro);
    });

    // ─────────────────────────────────────────────────────────
    //  FORMATAÇÃO (espelho de formatters.js, para a calculadora)
    // ─────────────────────────────────────────────────────────
    const BRL = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL' });

    function parseDecimalInput(value) {
        if (value == null || value === '') return null;
        if (typeof value === 'number') return Number.isFinite(value) ? value : null;
        let raw = String(value).trim().replace(/[^\d,.-]/g, '');
        if (!raw) return null;
        const lastComma = raw.lastIndexOf(',');
        const lastDot = raw.lastIndexOf('.');
        if (lastComma >= 0 && lastDot >= 0) {
            raw = lastComma > lastDot ? raw.replace(/\./g, '').replace(',', '.') : raw.replace(/,/g, '');
        } else if (lastComma >= 0) {
            raw = raw.replace(/\./g, '').replace(',', '.');
        } else if (/^-?[1-9]\d{0,2}(\.\d{3})+$/.test(raw)) {
            raw = raw.replace(/\./g, '');
        }
        const n = Number(raw);
        return Number.isFinite(n) ? n : null;
    }

    function calcRsPorTonelada(valor, pesoKg) {
        const v = parseDecimalInput(valor);
        const p = parseDecimalInput(pesoKg);
        if (v == null || p == null || !(p > 0)) return null;
        const r = v / (p / 1000);
        return Number.isFinite(r) ? r : null;
    }

    const fmtRsTon = v => (v == null ? '—' : BRL.format(v) + '/t');

    // Marcas combinantes U+0300–U+036F (acentos após a decomposição NFD).
    const COMBINING = new RegExp('[' + String.fromCharCode(0x300) + '-' + String.fromCharCode(0x36f) + ']', 'g');

    function normalize(s) {
        return String(s || '').normalize('NFD').replace(COMBINING, '').toUpperCase().trim();
    }

    // ─────────────────────────────────────────────────────────
    //  MODAIS — pilha: o último aberto fica por cima; Escape fecha o topo
    // ─────────────────────────────────────────────────────────
    const focusStack = [];

    function openOverlays() { return $$('#modais > .overlay'); }
    function topOverlay() { const all = openOverlays(); return all[all.length - 1] || null; }
    function overlayByName(name) { return $(`#modais > .overlay[data-modal="${name}"]`); }

    function closeOverlay(ov, opts) {
        if (!ov || !ov.isConnected) return;
        const o = opts || {};
        if (ov._fim) ov._fim();
        ov.remove();
        const prev = focusStack.pop();
        if (prev && document.contains(prev) && typeof prev.focus === 'function') prev.focus();
    }

    function initOverlay(ov) {
        if (!ov || ov.dataset.ready) return;
        ov.dataset.ready = '1';
        // Painel do mesmo tipo já aberto (clique duplo): fica só o novo.
        const name = ov.dataset.modal;
        $$(`#modais > .overlay[data-modal="${name}"]`).forEach(o => {
            if (o === ov) return;
            if (o._fim) o._fim();
            o.remove();
        });
        if (name === 'mapaOverlay') abrirMapaJanela(ov);

        const focus = $('[autofocus]', ov) || $('input:not([type=hidden]), textarea, select, button', ov);
        if (focus) {
            setTimeout(() => {
                focus.focus();
                if (focus.matches('[data-select]') && focus.select) focus.select();
            }, 0);
        }
        if (ov.matches('[data-calc]') || $('[data-calc]', ov)) calcRefresh($('[data-calc]', ov) || ov);
        if (ov.dataset.kind === 'alert') alertOpen(ov);
    }

    // O mapa da viagem da linha sobre o painel (Ctrl+Alt+Q), sem janela: só
    // o caminhão da viagem, com o balão aberto (data-mpa-fixar), e o resto
    // como no mapa enquanto ele está aberto (os ouvintes saem ao fechar).
    function abrirMapaJanela(ov) {
        const raiz = $('.mpa', ov);
        if (!raiz) return;
        const fim = new AbortController();
        ov._fim = () => fim.abort();
        initMapa(raiz, fim.signal);
    }

    document.addEventListener('htmx:beforeSwap', e => {
        // Abrindo um painel novo: guarda o foco para devolver ao fechar.
        if (e.detail.target && e.detail.target.id === 'modais') focusStack.push(document.activeElement);
    });

    document.addEventListener('htmx:afterSettle', () => { openOverlays().forEach(initOverlay); });

    document.addEventListener('click', e => {
        const closeBtn = e.target.closest('[data-close]');
        if (closeBtn) {
            const ov = closeBtn.closest('.overlay');
            if (ov) { e.preventDefault(); closeOverlay(ov); }
            return;
        }
        // Clique fora do painel fecha, salvo em edição (data-lock).
        if (e.target.classList && e.target.classList.contains('overlay') && !e.target.hasAttribute('data-lock')) {
            closeOverlay(e.target);
        }
    });

    // Fecha DEPOIS dos outros eventos do mesmo HX-Trigger (toast, recarga):
    // eles são disparados no formulário do painel, e um formulário já
    // removido do documento não propaga nada até o document.
    document.addEventListener('modal-fechar', e => {
        const name = e.detail && (e.detail.value || e.detail);
        setTimeout(() => closeOverlay(overlayByName(name), { silent: true }), 0);
    });

    // Copiar uma tabela (a planilha da linha, botão Gerar do cálculo de
    // diárias): vai como tabela (colar no Excel separa as células) e como
    // texto com tabulações.
    document.addEventListener('click', e => {
        const btn = e.target.closest && e.target.closest('[data-copiar-tabela]');
        if (!btn) return;
        const tab = $(btn.dataset.copiarTabela);
        if (!tab) return;
        const texto = $$('tr', tab).map(tr => $$('th, td', tr).map(c => c.textContent.replace(/\s+/g, ' ').trim()).join('\t')).join('\n');
        const html = '<table>' + $$('tr', tab).map(tr => '<tr>' + $$('th, td', tr).map(c => {
            const el = document.createElement(c.tagName);
            el.textContent = c.textContent.replace(/\s+/g, ' ').trim();
            return el.outerHTML;
        }).join('') + '</tr>').join('') + '</table>';
        const ok = () => showToast('Planilha copiada. Cole no Excel ou no e-mail.', 'success');
        const naMao = () => {
            // Sem a área de transferência (http ou navegador antigo): a
            // tabela fica selecionada para o Ctrl+C.
            const r = document.createRange();
            r.selectNode(tab);
            const sel = window.getSelection();
            sel.removeAllRanges();
            sel.addRange(r);
            let copiou = false;
            try { copiou = document.execCommand('copy'); } catch (_) { copiou = false; }
            if (copiou) ok(); else showToast('A tabela está selecionada: use Ctrl+C para copiar.', 'warning');
        };
        if (navigator.clipboard && window.ClipboardItem) {
            navigator.clipboard.write([new ClipboardItem({
                'text/html': new Blob([html], { type: 'text/html' }),
                'text/plain': new Blob([texto], { type: 'text/plain' })
            })]).then(ok, naMao);
        } else if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(texto).then(ok, naMao);
        } else {
            naMao();
        }
    });

    // Copiar um texto da página (o código de convite e o endereço do
    // cadastro em Administração → Usuários; data-copiado: o aviso). Sem a
    // área de transferência, o texto fica selecionado.
    document.addEventListener('click', e => {
        const btn = e.target.closest && e.target.closest('[data-copiar-texto]');
        if (!btn) return;
        const el = $(btn.dataset.copiarTexto);
        if (!el) return;
        const naMao = () => {
            const r = document.createRange();
            r.selectNodeContents(el);
            const sel = window.getSelection();
            sel.removeAllRanges();
            sel.addRange(r);
            showToast('O texto está selecionado: use Ctrl+C para copiar.', 'warning');
        };
        if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(el.textContent.trim()).then(() => showToast(btn.dataset.copiado || 'Copiado.', 'success'), naMao);
        } else {
            naMao();
        }
    });

    // Diária gerada (botão Gerar): a linha fica verde na lista, sem recarregar.
    document.addEventListener('diaria-gerada', e => {
        const id = String(e.detail && (e.detail.value != null ? e.detail.value : e.detail));
        $$('.dia-linha[data-id="' + id + '"]').forEach(tr => tr.classList.add('gerada'));
    });

    // Enter ou espaço num elemento marcado valem o clique (as linhas da
    // lista do cálculo de diárias, que são selecionadas pelo clique).
    document.addEventListener('keydown', e => {
        if ((e.key !== 'Enter' && e.key !== ' ') || e.repeat) return;
        const el = e.target.matches && e.target.matches('[data-enter-click]') ? e.target : null;
        if (!el) return;
        e.preventDefault();
        el.click();
    });

    // Enter num campo marcado envia (descarga: o botão habilitado; calculadora: salvar).
    document.addEventListener('keydown', e => {
        if (e.key !== 'Enter' || e.repeat) return;
        const input = e.target.closest && e.target.closest('[data-enter-submit]');
        if (!input) return;
        e.preventDefault();
        const form = input.form;
        const btn = form && $$('button[type=submit]', form).find(b => !b.disabled);
        if (btn) btn.click();
    });

    // Máscara de data nos campos marcados (janela de edição da linha):
    // data-mascara="datahora" → 00/00/0000 00:00:00; "data" → 00/00/0000. Só
    // entram números; as barras, o espaço e os dois-pontos aparecem sozinhos.
    // Colado "9/5/2026 8:05" ou "2026-05-09 08:05" ganha os zeros que faltam.
    const SEP_MASCARA = { 2: '/', 4: '/', 8: ' ', 10: ':', 12: ':' };
    function colarData(t) {
        const d2 = x => (x || '').padStart(2, '0');
        t = t.trim();
        let m = t.match(/^(\d{1,2})\/(\d{1,2})\/(\d{4})(?:[ T]+(\d{1,2}):(\d{1,2})(?::(\d{1,2}))?)?$/);
        if (m) return d2(m[1]) + d2(m[2]) + m[3] + (m[4] ? d2(m[4]) + d2(m[5]) + (m[6] ? d2(m[6]) : '') : '');
        m = t.match(/^(\d{4})-(\d{2})-(\d{2})(?:[ T]+(\d{1,2}):(\d{2})(?::(\d{2}))?)?/);
        if (m) return m[3] + m[2] + m[1] + (m[4] ? d2(m[4]) + m[5] + (m[6] || '') : '');
        return null;
    }
    document.addEventListener('input', e => {
        const el = e.target;
        if (!el.matches || !el.matches('input[data-mascara]')) return;
        const max = el.dataset.mascara === 'data' ? 8 : 14;
        const v = el.value;
        const colado = /^insertFrom(Paste|Drop)/.test(e.inputType || '') ? colarData(v) : null;
        const antes = v.slice(0, el.selectionStart).replace(/\D/g, '');
        let depois = v.slice(el.selectionStart).replace(/\D/g, '');
        if (antes.length + depois.length > max) depois = depois.slice(antes.length + depois.length - max);
        const dig = (colado !== null ? colado : antes + depois).slice(0, max);
        let novo = '';
        for (let i = 0; i < dig.length; i++) novo += (SEP_MASCARA[i] || '') + dig[i];
        if (novo === v) return;
        const n0 = colado !== null ? Infinity : antes.length;
        let p = 0;
        for (let n = 0; p < novo.length && n < n0; p++) if (/\d/.test(novo[p])) n++;
        el.value = novo;
        el.setSelectionRange(p, p);
    });

    // Formulários com confirmação (admin).
    document.addEventListener('submit', e => {
        const f = e.target.closest && e.target.closest('form[data-confirm]');
        if (f && !window.confirm(f.dataset.confirm)) e.preventDefault();
    }, true);

    // Usuários: escolher o modelo preenche a grade de acessos do formulário;
    // a caixa de cada tela fica destacada quando dá algum acesso.
    document.addEventListener('change', e => {
        const t = e.target;
        if (!t.matches) return;
        if (t.matches('select[data-modelo]')) {
            const grade = {};
            ((t.selectedOptions[0] && t.selectedOptions[0].dataset.grade) || '').split(';').forEach(p => {
                const [k, v] = p.split('=');
                if (k) grade[k] = v;
            });
            $$('select[name^="n_"]', t.form).forEach(s => {
                s.value = grade[s.name.slice(2)] || '0';
                s.classList.toggle('on', s.value !== '0');
            });
        } else if (t.matches('.acesso-grade select')) {
            t.classList.toggle('on', t.value !== '0');
        }
    });

    // Calculadora: "Salvar cálculo" (ou Enter) abre por cima a caixa da
    // Obs. Valor Descarga; o cálculo só é enviado (evento calc-confirmado)
    // quando ela é salva. Cancelar volta para a calculadora sem gravar.
    document.addEventListener('submit', e => {
        const form = e.target;
        if (!form.matches) return;
        if (form.matches('form[data-calc-obs]')) {
            e.preventDefault();
            openCalcObs(form);
        } else if (form.matches('form[data-obs-form]')) {
            e.preventDefault();
            confirmCalcObs(form);
        }
    }, true);

    function openCalcObs(calcForm) {
        const tpl = $('template[data-obs-dialog]', calcForm.closest('.overlay'));
        const modais = $('#modais');
        if (!tpl || !modais) return;
        const ov = tpl.content.firstElementChild.cloneNode(true);
        $('input[name=obs]', ov).value = calcForm.elements.obs.value;
        focusStack.push(document.activeElement);
        modais.appendChild(ov);
        initOverlay(ov);
    }

    function confirmCalcObs(obsForm) {
        // Obrigatória: vazia (ou só espaços), a caixa fica aberta com o aviso.
        const campo = obsForm.elements.obs;
        const erro = $('[data-obs-erro]', obsForm);
        if (campo && !campo.value.trim()) {
            if (erro) erro.hidden = false;
            campo.classList.add('erro');
            campo.focus();
            return;
        }
        const calcOv = overlayByName('calcOverlay');
        const calcForm = calcOv && $('form[data-calc-obs]', calcOv);
        closeOverlay(obsForm.closest('.overlay'), { silent: true });
        if (calcForm) window.htmx.trigger(calcForm, 'calc-confirmado');
    }

    // Cálculo gravado com a Valor Dif Descarga: o botão Calculadora da janela
    // de datas aberta (por baixo da calculadora) fica verde na hora.
    document.addEventListener('calc-gravado', e => {
        const id = String((e.detail && (e.detail.value !== undefined ? e.detail.value : e.detail)) || '');
        $$('#modais > .overlay[data-modal="docDateOverlay"]').forEach(ov => {
            const b = ov.dataset.trip === id && $('[data-calc-btn]', ov);
            if (!b) return;
            b.classList.remove('btn-accent');
            b.classList.add('btn-calc-ok');
            b.title = 'Valor Dif Descarga já gravada. Abrir calculadora de R$/Tonelada';
        });
    });

    // O texto digitado na caixa acompanha o cálculo (sobrevive a um Cancelar).
    document.addEventListener('input', e => {
        if (!e.target.matches || !e.target.matches('form[data-obs-form] input[name=obs]')) return;
        if (e.target.value.trim()) {
            const erro = $('[data-obs-erro]', e.target.form);
            if (erro) erro.hidden = true;
            e.target.classList.remove('erro');
        }
        const calcOv = overlayByName('calcOverlay');
        const calcForm = calcOv && $('form[data-calc-obs]', calcOv);
        if (calcForm) calcForm.elements.obs.value = e.target.value;
    });

    // Aviso de "alterado por outra pessoa" num painel aberto (não sobrescreve).
    function markStale(ids, by, at) {
        openOverlays().forEach(ov => {
            const id = Number(ov.dataset.trip || 0);
            if (!id || (ids && ids.length && ids.indexOf(id) === -1)) return;
            if (!ids || !ids.length) return;
            const warn = $('[data-stale]', ov);
            if (!warn) return;
            warn.textContent = `Este registro foi alterado por ${by || 'outro usuário'} às ${at || ''}. Feche e abra de novo para ver a versão atual.`;
            warn.hidden = false;
        });
    }

    // ─────────────────────────────────────────────────────────
    //  CALCULADORA R$/TONELADA (conta local, recalcula a cada tecla)
    // ─────────────────────────────────────────────────────────
    function calcRefresh(form) {
        if (!form) return;
        const peso = form.dataset.peso;
        const atual = calcRsPorTonelada(form.dataset.valor, peso);
        const input = $('[data-calc-input]', form);
        const solicitado = calcRsPorTonelada(input ? input.value : '', peso);
        const rsEl = $('[data-calc-rs]', form);
        const diffEl = $('[data-calc-diff]', form);
        if (rsEl) rsEl.textContent = fmtRsTon(solicitado);
        if (!diffEl) return;
        // Sem os dois lados não há diferença: "0,00" seria lido como "igual".
        if (atual == null || solicitado == null) { diffEl.textContent = '—'; diffEl.className = ''; return; }
        const diff = solicitado - atual;
        const sinal = diff > 0 ? '+ ' : (diff < 0 ? '− ' : '');
        diffEl.textContent = sinal + fmtRsTon(Math.abs(diff));
        diffEl.className = diff > 0 ? 'is-above' : (diff < 0 ? 'is-below' : '');
    }
    document.addEventListener('input', e => {
        if (e.target.matches && e.target.matches('[data-calc-input]')) calcRefresh(e.target.form);
    });

    // ─────────────────────────────────────────────────────────
    //  PAINEL DE ALERTAS (card) — itens dispensados só na tela;
    //  o subtítulo conta AEs pelo índice oficial
    // ─────────────────────────────────────────────────────────
    const alertState = { dismissed: new Set() };

    function alertRender(ov) {
        const rows = $$('tbody tr[data-key]', ov);
        let n = 0;
        rows.forEach(tr => {
            tr.hidden = alertState.dismissed.has(tr.dataset.key);
            if (!tr.hidden) n++;
        });
        const table = $('table', ov);
        if (table) table.hidden = n === 0;
        const empty = $('[data-empty]', ov);
        if (empty) empty.hidden = n > 0;
        const info = $('[data-ae-count]', ov);
        const sub = $('.panel-sub', ov);
        if (sub && info) {
            sub.textContent = `${n} documento(s) em ${info.dataset.aeCount} AE(s) há ${info.dataset.hours}h+ no cliente · Competência ${ov.dataset.label}`;
        }
    }

    function alertOpen(ov) { alertState.dismissed.clear(); alertRender(ov); }

    document.addEventListener('click', e => {
        const btn = e.target.closest('[data-dismiss]');
        if (!btn) return;
        const ov = btn.closest('.overlay');
        alertState.dismissed.add(btn.closest('tr').dataset.key);
        alertRender(ov);
    });

    // Recarga da lista aberta após uma alteração (mantém o que foi dispensado).
    function refreshListPanels() {
        const ov = overlayByName('alertOverlay');
        if (!ov || !ov.dataset.refresh) return;
        fetch(ov.dataset.refresh, { headers: { 'HX-Request': 'true', 'X-Client-Id': CLIENT_ID }, credentials: 'same-origin' })
            .then(r => (r.ok ? r.text() : null))
            .then(html => {
                if (html == null || !ov.isConnected) return;
                $('[data-body]', ov).innerHTML = html;
                alertRender(ov);
            })
            .catch(() => { });
    }

    // ─────────────────────────────────────────────────────────
    //  SINOS DE NOTIFICAÇÕES (painel: consultas à OpenTech; mapa: chegadas
    //  ao cliente). Abrir o sino marca as notificações como vistas (por
    //  pessoa, no servidor); as novas ficam destacadas enquanto ele está
    //  aberto. Clicar numa chegada destaca a viagem no mapa.
    // ─────────────────────────────────────────────────────────
    document.addEventListener('click', e => {
        const sino = e.target.closest && e.target.closest('[data-notif]');
        if (!sino) return;
        if (e.target.closest('[data-menu-toggle]')) {
            const badge = $('[data-notif-badge]', sino);
            if (!badge || !CSRF) return;
            badge.remove();
            const corpo = new URLSearchParams({ ate: sino.dataset.ultima || '0' });
            fetch(sino.dataset.vistas, { method: 'POST', headers: { 'X-CSRF-Token': CSRF }, body: corpo, credentials: 'same-origin' }).catch(() => { });
            return;
        }
        const item = e.target.closest('.notif-item');
        if (!item) return;
        closeMenus();
        if (item.dataset.mapaAe) {
            document.dispatchEvent(new CustomEvent('mapa-destacar', { detail: { ae: item.dataset.mapaAe, doc: item.dataset.mapaDoc || '' } }));
        }
    });

    // Celular: tela de até 760 px de largura (a mesma medida do CSS).
    const telaDeCelular = window.matchMedia('(max-width: 760px)');

    // ─────────────────────────────────────────────────────────
    //  MENU DO USUÁRIO
    // ─────────────────────────────────────────────────────────
    document.addEventListener('click', e => {
        const toggle = e.target.closest('[data-menu-toggle]');
        $$('[data-menu-panel]').forEach(p => {
            const own = toggle && p.parentElement.contains(toggle);
            if (own) {
                p.hidden = !p.hidden;
                toggle.setAttribute('aria-expanded', String(!p.hidden));
                if (!p.hidden) encaixarMenu(p);
            } else if (!p.contains(e.target)) {
                p.hidden = true;
            }
        });
    });
    // O menu abre alinhado à direita do seu botão; quando o botão não é o
    // último do cabeçalho (o sino, no celular), o menu passaria da borda
    // esquerda da tela: desliza para o lado até caber inteiro. No celular, o
    // painel das notificações fica no meio da tela.
    function encaixarMenu(p) {
        p.style.right = '';
        const folga = 8, r = p.getBoundingClientRect(), largura = document.documentElement.clientWidth;
        let dx = 0;
        if (p.classList.contains('notif-menu') && telaDeCelular.matches) dx = (largura - r.width) / 2 - r.left;
        else if (r.left < folga) dx = folga - r.left;
        else if (r.right > largura - folga) dx = largura - folga - r.right;
        if (dx) p.style.right = (-dx) + 'px';
    }
    window.addEventListener('resize', () => $$('[data-menu-panel]').forEach(p => { if (!p.hidden) encaixarMenu(p); }));

    function closeMenus() {
        let any = false;
        $$('[data-menu-panel]').forEach(p => { if (!p.hidden) { p.hidden = true; any = true; } });
        return any;
    }

    // ─────────────────────────────────────────────────────────
    //  TEMPO REAL (SSE)
    // ─────────────────────────────────────────────────────────
    const liveHandlers = [];
    function onLive(fn) { liveHandlers.push(fn); }

    function startLive() {
        if (!window.EventSource || !CSRF) return;
        const status = $('#liveStatus');
        // A tela vai junto: a administração vê quem está online e onde (Acessos).
        const es = new EventSource('/eventos?aba=' + encodeURIComponent(CLIENT_ID) + '&tela=' + encodeURIComponent(page));
        es.addEventListener('open', () => { if (status) { status.textContent = '● ao vivo'; status.style.color = ''; } });
        es.addEventListener('error', () => { if (status) { status.textContent = '○ reconectando…'; status.style.color = '#F59E0B'; } });
        // O Faturamento (WMS) pediu o cadastro de Valor de Descarga: a tela
        // principal abre a janela (só chega a quem pode cadastrar), se ela
        // ainda não estiver aberta.
        es.addEventListener('descarga', () => {
            if (!$('#modais > .overlay[data-modal="clientesOverlay"]')) document.body.dispatchEvent(new CustomEvent('descarga-pedida'));
        });
        // Terminou uma consulta à OpenTech (só chega a quem tem o acesso
        // "Km percorrido no trajeto"): notificação do sistema.
        es.addEventListener('rastreio', ev => notificarRastreio(ev.data));
        // Terminou uma consulta à OpenTech (só chega a quem tem algum sino ou
        // o mapa): os sinos voltam a ser lidos (o aberto, só quando fechar) e
        // o Mapa de Entregas recarrega.
        es.addEventListener('consulta', () => {
            $$('[data-notif]').forEach(el => {
                const aberto = $('[data-menu-panel]', el);
                if (window.htmx && (!aberto || aberto.hidden)) htmx.trigger(el, 'atualizar');
            });
            document.dispatchEvent(new CustomEvent('consulta-terminada'));
        });
        es.addEventListener('mudanca', ev => {
            let data;
            try { data = JSON.parse(ev.data); } catch (err) { return; }
            if (data.propria) return; // a própria aba já se atualizou
            liveHandlers.forEach(fn => { try { fn(data); } catch (err) { console.error(err); } });
        });
    }

    // ─────────────────────────────────────────────────────────
    //  NOTIFICAÇÕES DO RASTREIO (OpenTech): a cada consulta, uma notificação
    //  do sistema (no Windows, a Central de Notificações), com o Aslam aberto
    //  em alguma aba. O usuário autoriza pelo menu; desativar fica guardado
    //  neste navegador.
    // ─────────────────────────────────────────────────────────
    const NOTIF_CHAVE = 'aslam-notif-rastreio';
    function notifSuportada() { return 'Notification' in window && window.isSecureContext; }
    function notifDesligada() { try { return localStorage.getItem(NOTIF_CHAVE) === 'off'; } catch (err) { return false; } }
    function notifAtiva() { return notifSuportada() && Notification.permission === 'granted' && !notifDesligada(); }

    function initNotifRastreio() {
        const btn = $('[data-notif-rastreio]');
        if (!btn || !notifSuportada()) return;
        const rotulo = btn.querySelector('[data-notif-rotulo]');
        const pintar = () => {
            rotulo.textContent = Notification.permission === 'denied' ? 'Notificações da OpenTech: bloqueadas'
                : notifAtiva() ? 'Desativar notificações da OpenTech' : 'Ativar notificações da OpenTech';
        };
        btn.hidden = false;
        pintar();
        btn.addEventListener('click', async () => {
            if (Notification.permission === 'denied') {
                showToast('As notificações estão bloqueadas para este site no navegador. Libere em Configurações do site (cadeado na barra de endereço) → Notificações.', 'warning');
                return;
            }
            if (Notification.permission === 'default') {
                if (await Notification.requestPermission() !== 'granted') { pintar(); return; }
                try { localStorage.removeItem(NOTIF_CHAVE); } catch (err) { /* sem armazenamento: fica ativa */ }
                showToast('Notificações da OpenTech ativadas: uma a cada consulta, com o Aslam aberto em alguma aba.');
            } else {
                const desligar = notifAtiva();
                try { localStorage.setItem(NOTIF_CHAVE, desligar ? 'off' : 'on'); } catch (err) { /* sem armazenamento */ }
                showToast(desligar ? 'Notificações da OpenTech desativadas neste navegador.' : 'Notificações da OpenTech ativadas.');
            }
            pintar();
        });
    }

    function notificarRastreio(dados) {
        if (!notifAtiva()) return;
        let a;
        try { a = JSON.parse(dados); } catch (err) { return; }
        // Várias abas abertas: só a primeira mostra. A trava (Web Locks) faz
        // as abas conferirem a marcação uma de cada vez; a tag também junta.
        const mostrar = () => {
            try {
                if (localStorage.getItem(NOTIF_CHAVE + '-ultima') === String(a.id)) return;
                localStorage.setItem(NOTIF_CHAVE + '-ultima', String(a.id));
            } catch (err) { /* sem armazenamento: a tag evita a repetição */ }
            try {
                const n = new Notification(a.titulo, { body: a.texto, tag: 'aslam-rastreio-' + a.id, icon: '/static/icone-192.png', lang: 'pt-BR' });
                n.onclick = () => { window.focus(); n.close(); if (page !== 'mapa') location.href = '/mapa'; };
            } catch (err) { console.error(err); }
        };
        if (navigator.locks) navigator.locks.request(NOTIF_CHAVE, mostrar); else mostrar();
    }

    function debounce(fn, ms) {
        let t = null;
        return function () { clearTimeout(t); t = setTimeout(fn, ms); };
    }

    function isTypingTarget(t) {
        if (!t) return false;
        const tag = String(t.tagName || '').toUpperCase();
        return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || t.isContentEditable === true;
    }

    // ═════════════════════════════════════════════════════════
    //  PAINEL PRINCIPAL
    // ═════════════════════════════════════════════════════════
    function initPainel() {
        const form = $('#estado');
        if (!form) return;
        const field = name => form.elements[name];
        const SEARCH_DEBOUNCE_MS = 200;
        let selectedId = '';

        const api = {
            comp: () => field('c').value,
            reload(opts) {
                const o = opts || {};
                if (o.c != null) field('c').value = o.c;
                if (o.f != null) field('f').value = o.f;
                if (o.p != null) field('p').value = o.p;
                window.htmx.trigger(form, 'reload');
            }
        };
        window.AslamPainel = api;

        // URL acompanha o estado: recarregar a página mostra a mesma tela.
        function syncUrl(push) {
            const q = new URLSearchParams();
            ['c', 'f', 'd', 'q', 'p'].forEach(k => {
                const v = (field(k).value || '').trim();
                if (v && !(k === 'f' && v === 'all') && !(k === 'p' && v === '1')) q.set(k, v);
            });
            const url = '/' + (q.toString() ? '?' + q.toString() : '');
            if (push) history.pushState(null, '', url); else history.replaceState(null, '', url);
        }

        let lastComp = api.comp();
        // No celular a tela inteira rola e a paginação fica no fim: ao trocar
        // de página, a tabela volta para o começo dela.
        let trocouDePagina = false;
        document.addEventListener('htmx:afterSwap', e => {
            if (!e.detail.target || e.detail.target.id !== 'tabela') return;
            const t = $('#tabela');
            if (trocouDePagina && t && window.matchMedia('(max-width: 760px)').matches && t.getBoundingClientRect().top < 0) t.scrollIntoView({ block: 'start' });
            trocouDePagina = false;
            if (t) {
                field('p').value = t.dataset.page; // o servidor ajusta página fora do intervalo
                renderPager(Number(t.dataset.pages), Number(t.dataset.page));
            }
            reapplySelection();
            const comp = api.comp();
            syncUrl(comp !== lastComp);
            lastComp = comp;
        });
        window.addEventListener('popstate', () => location.reload());

        // ── Filtro de data e busca ──
        const search = $('#search');
        const searchClear = $('#searchClear');
        const filterDate = $('#filterDate');
        const syncSearchClear = () => searchClear && searchClear.classList.toggle('show', !!(search && search.value));
        const searchLater = debounce(() => api.reload({ p: 1 }), SEARCH_DEBOUNCE_MS);
        form.addEventListener('submit', e => e.preventDefault());
        if (search) search.addEventListener('input', () => { syncSearchClear(); searchLater(); });
        if (filterDate) filterDate.addEventListener('input', () => api.reload({ p: 1 }));
        if (searchClear) searchClear.addEventListener('click', () => {
            search.value = '';
            syncSearchClear();
            api.reload({ p: 1 });
            search.focus();
        });

        // ── Cards, início, limpar filtros, meses ──
        document.addEventListener('click', e => {
            const card = e.target.closest('#statsWrap .stat-card');
            if (card) {
                if (card.id === 'statAlertCard') {
                    ajax('GET', '/painel/alertas?c=' + encodeURIComponent(api.comp()), { target: '#modais', swap: 'beforeend' });
                } else {
                    api.reload({ f: card.dataset.filter, p: 1 });
                }
                return;
            }
            if (e.target.closest('#navHome')) { api.reload({ f: 'all', p: 1 }); return; }
            if (e.target.closest('#navCalendar')) {
                ajax('GET', '/competencias?c=' + encodeURIComponent(api.comp()), { target: '#modais', swap: 'beforeend' });
                return;
            }
            if (e.target.closest('#btnClearFilters')) {
                search.value = '';
                filterDate.value = '';
                syncSearchClear();
                api.reload({ f: 'all', p: 1 });
                return;
            }
            const mes = e.target.closest('.month-btn[data-comp]');
            if (mes && !mes.disabled) {
                closeOverlay(mes.closest('.overlay'));
                api.reload({ c: mes.dataset.comp, f: 'all', p: 1 });
                return;
            }
            if (e.target.closest('#btnImportDanfe')) { startImport('danfe'); return; }

            // Seleção de linha (para os atalhos), fora dos botões.
            const tr = e.target.closest('#tbody tr[data-id]');
            if (tr && !e.target.closest('button')) {
                selectedId = tr.dataset.id;
                reapplySelection();
            }
            if (e.target.closest('#tbody button')) hideTip();
        });

        function reapplySelection() {
            $$('#tbody tr[data-id]').forEach(tr => tr.classList.toggle('row-selected', tr.dataset.id === selectedId));
        }

        // Busca pela viagem da linha (Ctrl+Alt+V ou três cliques na linha):
        // o número da viagem (AE) entra no lugar do que houver na busca.
        function buscarViagemDaLinha(tr) {
            if (!search) return;
            if (!tr) { showToast('Selecione uma linha primeiro para buscar a viagem.', 'danger'); return; }
            const ae = (tr.dataset.ae || '').trim();
            if (!ae) { showToast('A linha selecionada não tem número de viagem (Aut. Embarque).', 'danger'); return; }
            search.value = ae;
            syncSearchClear();
            api.reload({ p: 1 });
        }
        // Três cliques seguidos: o 3º clique da mesma série (e.detail === 3);
        // dois cliques não fazem nada além de selecionar a linha.
        document.addEventListener('click', e => {
            if (e.detail !== 3) return;
            const tr = e.target.closest('#tbody tr[data-id]');
            if (!tr || e.target.closest('button')) return;
            const sel = window.getSelection && window.getSelection();
            if (sel) sel.removeAllRanges(); // os cliques não deixam o texto da célula marcado
            selectedId = tr.dataset.id;
            reapplySelection();
            buscarViagemDaLinha(tr);
        });

        document.addEventListener('painel-ir', e => api.reload({ c: e.detail.c, p: 1 }));
        document.addEventListener('viagens-changed', () => { api.reload(); refreshListPanels(); });

        // ── Importações (uma por vez; o 2º clique não abre outro diálogo) ──
        let importing = false;
        function startImport(kind) {
            if (importing) return;
            const f = kind === 'danfe' ? $('#formDanfe') : null;
            if (!f) return;
            const input = $('input[type=file]', f);
            input.value = '';
            input.click();
        }
        [['#formDanfe', 'Importação de DANFE cancelada.']].forEach(([sel, msg]) => {
            const f = $(sel);
            if (!f) return;
            const input = $('input[type=file]', f);
            input.addEventListener('cancel', () => showToast(msg));
            input.addEventListener('change', () => {
                if (!input.files || !input.files.length) { showToast(msg); return; }
                if (sel === '#formDanfe') showToast('Lendo ' + input.files.length + ' PDF(s)…');
                window.htmx.trigger(f, 'submit');
            });
            f.addEventListener('htmx:beforeRequest', () => { importing = true; });
            f.addEventListener('htmx:afterRequest', () => { importing = false; input.value = ''; });
        });

        // ── Tooltip das datas (👁) e das observações (ⓘ) ──
        // O balão só aparece com interação: o ponteiro sobre o botão, ou o
        // foco que chegou a ele pelo teclado (Tab). O foco devolvido ao botão
        // quando a janela dele fecha, ou quando a pessoa volta à aba, não o
        // abre; e ele some quando o ponteiro ou o foco saem do botão.
        const tip = $('#docTip');
        const botaoDoTip = t => (t && t.closest) ? t.closest('#tbody [data-tip]') : null;
        let tipAnchor = null;
        let tipPorFoco = false;   // aberto pelo teclado (fica sem o ponteiro em cima)
        let tabRecente = false;   // a última tecla foi Tab
        let tipBloqueado = null;  // botão clicado: não reabre até o ponteiro sair dele
        function showTip(btn, porFoco) {
            if (!tip || btn === tipBloqueado) return;
            tipPorFoco = !!porFoco;
            if (tipAnchor === btn) return;
            const td = btn.closest('td');
            const tpl = $(btn.dataset.tip === 'info' ? 'template.tip-info' : 'template.tip-datas', td);
            if (!tpl) return;
            tipAnchor = btn;
            tip.innerHTML = '';
            tip.appendChild(tpl.content.cloneNode(true));
            tip.classList.toggle('doc-tip-info', btn.dataset.tip === 'info');
            tip.setAttribute('aria-hidden', 'false');
            const MARGIN = 10;
            tip.style.visibility = 'hidden';
            tip.classList.add('show');
            const rect = btn.getBoundingClientRect();
            const size = tip.getBoundingClientRect();
            let top = rect.bottom + 8;
            let left = rect.left + rect.width / 2 - size.width / 2;
            if (top + size.height > window.innerHeight - MARGIN) top = rect.top - size.height - 8;
            left = Math.max(MARGIN, Math.min(left, window.innerWidth - size.width - MARGIN));
            tip.style.top = Math.max(MARGIN, top) + 'px';
            tip.style.left = left + 'px';
            tip.style.visibility = '';
        }
        function hideTip() {
            tipAnchor = null;
            tipPorFoco = false;
            if (!tip) return;
            tip.classList.remove('show');
            tip.setAttribute('aria-hidden', 'true');
        }
        document.addEventListener('keydown', e => { tabRecente = e.key === 'Tab'; }, true);
        document.addEventListener('pointerdown', () => { tabRecente = false; }, true);
        document.addEventListener('mouseover', e => {
            const b = botaoDoTip(e.target);
            if (b) showTip(b, false);
        });
        document.addEventListener('mouseout', e => {
            const b = botaoDoTip(e.target);
            if (!b || (e.relatedTarget && b.contains(e.relatedTarget))) return;
            if (b === tipBloqueado) tipBloqueado = null;
            hideTip();
        });
        // O ponteiro andou e já não está sobre o botão do balão (o botão saiu
        // de baixo dele: a tabela recarregou, uma janela abriu por cima).
        document.addEventListener('mousemove', e => {
            if (tipBloqueado && !tipBloqueado.contains(e.target)) tipBloqueado = null;
            if (tipAnchor && !tipPorFoco && !(tipAnchor.isConnected && tipAnchor.contains(e.target))) hideTip();
        });
        document.addEventListener('focusin', e => {
            const b = botaoDoTip(e.target);
            if (b && tabRecente) showTip(b, true);
            else if (tipPorFoco) hideTip();
        });
        document.addEventListener('focusout', e => {
            if (tipPorFoco && e.target === tipAnchor) hideTip();
        });
        document.addEventListener('click', e => {
            const b = botaoDoTip(e.target);
            if (b) { hideTip(); tipBloqueado = b; }
        }, true);
        window.addEventListener('blur', hideTip);
        document.addEventListener('visibilitychange', hideTip);
        window.addEventListener('resize', hideTip);
        document.addEventListener('scroll', hideTip, true);
        document.addEventListener('htmx:beforeSwap', hideTip);

        // ── Paginação adaptativa: tantos números quantos cabem no rodapé ──
        const PAGER_MIN_SLOTS = 3, PAGER_FALLBACK_SLOTS = 7, PAGER_SAFETY_PX = 12;
        let pagerState = { pages: 1, page: 1 };

        function measureSlots(pager, pageCount) {
            const foot = pager.parentElement;
            if (!foot) return PAGER_FALLBACK_SLOTS;
            const probe = document.createElement('div');
            probe.className = 'pg';
            probe.textContent = String(pageCount);
            probe.style.cssText = 'position:absolute;visibility:hidden;pointer-events:none';
            pager.appendChild(probe);
            const btnWidth = probe.getBoundingClientRect().width;
            pager.removeChild(probe);
            const info = $('#footInfo', foot);
            const footWidth = foot.clientWidth;
            const infoWidth = info ? info.getBoundingClientRect().width : 0;
            if (!btnWidth || !footWidth) return PAGER_FALLBACK_SLOTS;
            const gap = parseFloat(getComputedStyle(pager).columnGap) || 0;
            const available = Math.max(0, footWidth - infoWidth - PAGER_SAFETY_PX);
            return Math.max(PAGER_MIN_SLOTS, Math.floor((available + gap) / (btnWidth + gap)) - 2);
        }

        // As pontas viram âncoras (1 e N) e reticências só quando há página
        // escondida; a página atual nunca é substituída.
        function buildPageItems(pageCount, current, slots) {
            if (slots >= pageCount) return Array.from({ length: pageCount }, (_, i) => i + 1);
            let start = current - Math.floor((slots - 1) / 2);
            let end = start + slots - 1;
            if (start < 1) { start = 1; end = slots; }
            if (end > pageCount) { end = pageCount; start = pageCount - slots + 1; }
            const items = [];
            for (let i = start; i <= end; i++) items.push(i);
            const last = items.length - 1;
            if (start > 1) {
                if (items[0] !== current) items[0] = 1;
                if (start > 2 && items.length > 1 && items[1] !== current) items[1] = '…';
            }
            if (end < pageCount) {
                if (items[last] !== current) items[last] = pageCount;
                if (end < pageCount - 1 && items.length > 2 && items[last - 1] !== current) items[last - 1] = '…';
            }
            return items;
        }

        function renderPager(pageCount, current) {
            const pager = $('#pager');
            if (!pager) return;
            pagerState = { pages: pageCount, page: current };
            pager.textContent = '';
            if (!(pageCount > 1)) return;
            const add = (label, p, cls) => {
                const d = document.createElement('div');
                d.className = 'pg' + (cls ? ' ' + cls : '');
                d.textContent = label;
                if (p != null) d.dataset.page = p;
                pager.appendChild(d);
            };
            add('‹', current - 1, current === 1 ? 'disabled' : '');
            buildPageItems(pageCount, current, measureSlots(pager, pageCount)).forEach(it => {
                if (it === '…') add('…', null, 'disabled');
                else add(String(it), it, it === current ? 'on' : '');
            });
            add('›', current + 1, current === pageCount ? 'disabled' : '');
        }

        document.addEventListener('click', e => {
            const pg = e.target.closest('#pager .pg');
            if (!pg || pg.classList.contains('disabled') || pg.classList.contains('on')) return;
            const p = Number(pg.dataset.page);
            if (Number.isFinite(p)) { trocouDePagina = true; api.reload({ p: p }); }
        });
        if (window.ResizeObserver && $('#pager')) {
            const redraw = debounce(() => renderPager(pagerState.pages, pagerState.page), 120);
            new ResizeObserver(redraw).observe($('#pager').parentElement);
        }
        const t0 = $('#tabela');
        if (t0) renderPager(Number(t0.dataset.pages), Number(t0.dataset.page));

        // ── Atalhos ──
        document.addEventListener('keydown', e => {
            if (e.repeat) return;
            const key = typeof e.key === 'string' ? e.key.toLowerCase() : '';

            if (e.key === 'Escape') {
                if (closeMenus()) { e.preventDefault(); return; }
                const top = topOverlay();
                if (top) { e.preventDefault(); closeOverlay(top); }
                return;
            }
            if (isTypingTarget(e.target)) return;

            if (e.ctrlKey && e.altKey && (e.code === 'KeyD' || key === 'd')) {
                e.preventDefault();
                const datas = overlayByName('docDateOverlay');
                const id = selectedId || (datas && datas.dataset.trip);
                if (!id) { showToast('Selecione um documento primeiro para informar a descarga.', 'danger'); return; }
                ajax('GET', '/viagens/' + encodeURIComponent(id) + '/descarga', { target: '#modais', swap: 'beforeend' });
            }
            // Janela de edição da linha selecionada (Dados completos e Dados
            // Fiscais); o servidor confere a permissão de cada campo.
            if (e.ctrlKey && e.altKey && (e.code === 'KeyE' || key === 'e')) {
                e.preventDefault();
                if (overlayByName('linhaOverlay')) return;
                const datas = overlayByName('docDateOverlay');
                const id = selectedId || (datas && datas.dataset.trip);
                if (!id) { showToast('Selecione uma linha primeiro para editar os dados.', 'danger'); return; }
                ajax('GET', '/viagens/' + encodeURIComponent(id) + '/dados', { target: '#modais', swap: 'beforeend' });
            }
            // Cálculo de diárias: as diárias do mês do painel e os ajustes da
            // linha selecionada (sem linha, só a lista; clicar nela seleciona).
            if (e.ctrlKey && e.altKey && (e.code === 'KeyH' || key === 'h')) {
                e.preventDefault();
                if (overlayByName('diariasOverlay')) return;
                const datas = overlayByName('docDateOverlay');
                const id = selectedId || (datas && datas.dataset.trip) || '';
                ajax('GET', '/diarias?c=' + encodeURIComponent(api.comp()) + '&sel=' + encodeURIComponent(id), { target: '#modais', swap: 'beforeend' });
            }
            // A busca pela viagem (AE) da linha selecionada; também com três
            // cliques na linha.
            if (e.ctrlKey && e.altKey && (e.code === 'KeyV' || key === 'v')) {
                e.preventDefault();
                if (topOverlay()) return; // com uma janela aberta, a busca fica atrás dela
                const tr = selectedId ? $$('#tbody tr[data-id]').find(r => r.dataset.id === selectedId) : null;
                buscarViagemDaLinha(tr || null);
            }
            // O mapa sobre o painel só com a viagem da linha selecionada, com
            // o balão aberto; de novo (ou Esc, ou clique fora do mapa), fecha.
            if (e.ctrlKey && e.altKey && (e.code === 'KeyQ' || key === 'q')) {
                e.preventDefault();
                const aberto = overlayByName('mapaOverlay');
                if (aberto) { closeOverlay(aberto); return; }
                const datas = overlayByName('docDateOverlay');
                const id = selectedId || (datas && datas.dataset.trip);
                if (!id) { showToast('Selecione uma linha primeiro para ver a viagem no mapa.', 'danger'); return; }
                ajax('GET', '/viagens/' + encodeURIComponent(id) + '/mapa', { target: '#modais', swap: 'beforeend' });
            }
        });

        // ── Tempo real ──
        const liveReload = debounce(() => { api.reload(); refreshListPanels(); }, 400);
        onLive(data => {
            if (data.kind === 'usuarios' || data.kind === 'notas') return; // CTe/unidade das notas: o painel não mostra
            if (data.kind === 'parametros' || (data.comps || []).indexOf(api.comp()) !== -1) liveReload();
            if (data.ids && data.ids.length) markStale(data.ids, data.by, data.at);
        });
    }

    // ═════════════════════════════════════════════════════════
    //  DASHBOARD
    // ═════════════════════════════════════════════════════════
    function initDashboard() {
        const form = () => $('#dsh');
        if (!form()) return;
        let comVar = false;
        let openDd = null, ddSearch = '';

        const submit = () => { const f = form(); if (f) window.htmx.trigger(f, 'recarregar'); };
        const setField = (name, value) => { const f = form(); if (f && f.elements[name]) f.elements[name].value = value; };

        document.addEventListener('change', e => {
            const f = form();
            if (!f || !e.target.name || e.target.form !== f) return;
            const dd = e.target.closest('.lib-dd');
            openDd = dd ? dd.dataset.dd : null;
            ddSearch = dd ? ($('[data-dd-search]', dd) || {}).value || '' : '';
            submit();
        });

        document.addEventListener('click', e => {
            if (!form()) return;
            const set = e.target.closest('[data-set]');
            if (set) {
                e.preventDefault();
                setField(set.dataset.set, set.dataset.value);
                if (set.dataset.set === 'ldim') { setField('lcol', 'media'); setField('ldir', '-1'); }
                submit();
                return;
            }
            if (e.target.closest('[data-clear-months]')) {
                $$('input[name="m"]', form()).forEach(i => { i.checked = false; });
                submit();
                return;
            }
            if (e.target.closest('[data-reload]')) { submit(); return; }
            const th = e.target.closest('[data-sort-table] th[data-col]');
            if (th) {
                setField('lcol', th.dataset.col);
                setField('ldir', th.dataset.dir);
                submit();
                return;
            }
            const clr = e.target.closest('[data-dd-clear]');
            if (clr) {
                const dd = clr.closest('.lib-dd');
                $$('.lib-dd-list input', dd).forEach(i => { i.checked = false; });
                openDd = dd.dataset.dd;
                submit();
                return;
            }
            const see = e.target.closest('[data-see-all]');
            if (see) { see.textContent = see.dataset.seeAll; return; }
            // Clique fora fecha a lista aberta.
            $$('.lib-dd[open]').forEach(dd => { if (!dd.contains(e.target)) dd.open = false; });
        });

        document.addEventListener('input', e => {
            if (!e.target.matches || !e.target.matches('[data-dd-search]')) return;
            const dd = e.target.closest('.lib-dd');
            const termo = normalize(e.target.value);
            $$('.lib-dd-list label', dd).forEach(l => { l.hidden = !!termo && normalize(l.textContent).indexOf(termo) === -1; });
        });

        document.addEventListener('change', e => {
            if (e.target.id === 'dsh-chkVar') {
                comVar = e.target.checked;
                const k = $('#dsh-kpis');
                if (k) k.classList.toggle('com-var', comVar);
            }
        });

        // Depois de cada atualização: mantém a preferência "% vs. mês anterior"
        // e reabre a lista de seleção em uso (marcar vários clientes seguidos).
        document.addEventListener('htmx:afterSettle', () => {
            const chk = $('#dsh-chkVar');
            if (chk) chk.checked = comVar;
            const k = $('#dsh-kpis');
            if (k) k.classList.toggle('com-var', comVar);
            if (openDd) {
                const dd = $(`.lib-dd[data-dd="${openDd}"]`);
                if (dd) {
                    dd.open = true;
                    const s = $('[data-dd-search]', dd);
                    if (s && ddSearch) { s.value = ddSearch; s.dispatchEvent(new Event('input', { bubbles: true })); }
                }
                openDd = null;
            }
        });
        window.addEventListener('popstate', () => location.reload());

        document.addEventListener('keydown', e => {
            if (e.key !== 'Escape') return;
            if (closeMenus()) { e.preventDefault(); return; }
            const tag = e.target && e.target.tagName ? e.target.tagName.toUpperCase() : '';
            if (tag === 'SELECT' || tag === 'INPUT') { e.target.blur(); return; }
            const dd = $('.lib-dd[open]');
            if (dd) { dd.open = false; return; }
            location.href = '/';
        });

        // Tempo real: recarrega quando ninguém está mexendo nos filtros.
        const liveReload = debounce(() => {
            if ($('.lib-dd[open]') || document.body.classList.contains('is-busy')) { liveReload(); return; }
            submit();
        }, 1500);
        onLive(data => { if (data.kind !== 'usuarios' && data.kind !== 'notas') liveReload(); });
    }

    // ─────────────────────────────────────────────────────────
    //  ADMINISTRAÇÃO → DADOS COMPLETOS: edição da tabela A:AR.
    //  Tudo fica pendente na tela até "Gravar alterações"; só vai ao
    //  servidor o que mudou: células, linhas novas/duplicadas e exclusões.
    // ─────────────────────────────────────────────────────────
    function initDados() {
        const box = $('#dados');
        if (!box) return;
        const comp = box.dataset.comp;
        const scroll = $('.dados-scroll', box);
        const tabela = $('table.dados-tabela', box);
        const tbody = tabela.tBodies[0];
        // A mesma tabela serve a Dados completos e a Dados Fiscais: endereço,
        // gravação e chave dos filtros vêm da própria seção.
        const base = box.dataset.url || '/admin/dados';
        const extra = box.dataset.extra || '';
        const endpoint = box.dataset.gravar || '/admin/dados/gravar';
        const cols = $$('thead th[data-key]', tabela).map(th => ({
            key: th.dataset.key,
            calc: th.hasAttribute('data-calc') || th.hasAttribute('data-ro'),
            ext: th.hasAttribute('data-ext'), // vem de um módulo pela AE: linha nova não tem
            dica: th.dataset.dica || '',
            mascara: th.dataset.mascara || '',
            nome: th.lastChild ? th.lastChild.textContent : th.dataset.key,
        }));
        const btnEditar = $('[data-acao="editar"]', box);
        const btnGravar = $('[data-acao="gravar"]', box);
        const pendEl = $('[data-pendentes]', box);
        const errosEl = $('[data-erros]', box);
        const velhoEl = $('[data-desatualizado]', box);
        const acoesTpl = $('#dados-acoes');
        const editor = document.createElement('textarea');
        editor.className = 'dados-editor';
        editor.rows = 1;
        editor.hidden = true;
        editor.setAttribute('aria-label', 'Editar célula');
        scroll.appendChild(editor);

        let editando = false, celula = null, tmpSeq = 0, saindo = false, gravando = false;

        const celulas = tr => Array.prototype.slice.call(tr.cells, 1);
        const linhas = () => $$('tr', tbody).filter(tr => tr.dataset.id || tr.dataset.tmp);
        const valor = td => (td.dataset.v !== undefined ? td.dataset.v : td.textContent);
        const urlMes = mais => base + '?c=' + encodeURIComponent(comp) + extra + (editando ? '&editar=1' : '') + (mais || '');
        // Célula que não se edita: calculada, só leitura (informativa) ou travada na linha.
        const fixa = td => td.classList.contains('calc') || td.classList.contains('ro') || td.classList.contains('bloq') || td.classList.contains('rn');
        const sel = v => (window.CSS && CSS.escape ? CSS.escape(v) : v);

        function pendentes() {
            let n = 0;
            linhas().forEach(tr => {
                if (tr.dataset.tmp || tr.classList.contains('excluida')) n++;
                else n += $$('td.mudou', tr).length;
            });
            return n;
        }
        function atualizar() {
            if (!btnGravar) return; // só visualização: a tela não tem edição
            const n = pendentes();
            btnGravar.disabled = n === 0 || gravando;
            pendEl.textContent = n ? n + ' alteração(ões) pendente(s)' : 'Nenhuma alteração pendente';
        }

        // O original é guardado na primeira edição: é ele que o servidor
        // compara com o banco para saber se outra pessoa mexeu na célula.
        function setValor(td, v) {
            const tr = td.parentElement;
            if (!tr.dataset.tmp && td.dataset.o === undefined) td.dataset.o = td.textContent;
            td.dataset.v = v;
            td.textContent = v;
            if (!tr.dataset.tmp) td.classList.toggle('mudou', v !== td.dataset.o);
            td.classList.remove('erro');
            atualizar();
        }

        function ajustarAltura() {
            editor.style.height = 'auto';
            editor.style.height = Math.max(celula ? celula.offsetHeight : 26, editor.scrollHeight + 4) + 'px';
        }
        function abrir(td) {
            if (!editando || !td || fixa(td)) return;
            const tr = td.parentElement;
            if (!(tr.dataset.id || tr.dataset.tmp) || tr.classList.contains('excluida')) return;
            fechar(true);
            celula = td;
            const col = cols[td.cellIndex - 1];
            editor.value = valor(td);
            editor.placeholder = col ? col.dica : '';
            if (col && col.mascara) editor.setAttribute('inputmode', 'numeric');
            else editor.removeAttribute('inputmode');
            editor.style.left = (tabela.offsetLeft + td.offsetLeft) + 'px';
            editor.style.top = (tabela.offsetTop + td.offsetTop) + 'px';
            editor.style.width = Math.max(td.offsetWidth, 200) + 'px';
            editor.hidden = false;
            ajustarAltura();
            editor.focus();
            editor.select();
        }
        function fechar(confirmar) {
            if (!celula) return;
            const td = celula;
            celula = null;
            editor.hidden = true;
            if (confirmar) {
                const v = editor.value.replace(/\r\n?/g, '\n');
                if (v !== valor(td)) setValor(td, v);
            }
        }
        function mover(td, dLinha, dCol) {
            const tr = td.parentElement;
            let alvo = null;
            if (dCol) {
                let i = td.cellIndex + dCol;
                while (i > 0 && i < tr.cells.length && fixa(tr.cells[i])) i += dCol;
                if (i > 0 && i < tr.cells.length) alvo = tr.cells[i];
            } else {
                const prox = r => (dLinha > 0 ? r.nextElementSibling : r.previousElementSibling);
                let r = prox(tr);
                while (r && (r.classList.contains('excluida') || r.classList.contains('filtrada') || !(r.dataset.id || r.dataset.tmp))) r = prox(r);
                if (r) alvo = r.cells[td.cellIndex];
            }
            if (alvo) {
                alvo.scrollIntoView({ block: 'nearest', inline: 'nearest' });
                abrir(alvo);
            }
        }
        // Máscara 00/00/0000 00:00:00: só entram números; as barras, o espaço e
        // os dois-pontos aparecem sozinhos antes do número seguinte.
        const mascarada = () => { const c = celula && cols[celula.cellIndex - 1]; return !!(c && c.mascara === 'datahora'); };
        const SEPARADOR = { 2: '/', 4: '/', 8: ' ', 10: ':', 12: ':' };
        const comMascara = d => { let s = ''; for (let i = 0; i < d.length && i < 14; i++) s += (SEPARADOR[i] || '') + d[i]; return s; };
        const doisDig = x => (x || '').padStart(2, '0');
        // Colado: "9/5/2026 8:05" ou "2026-05-09 08:05" ganham os zeros que faltam.
        function numerosColados(t) {
            t = t.trim();
            let m = t.match(/^(\d{1,2})\/(\d{1,2})\/(\d{4})(?:[ T]+(\d{1,2}):(\d{1,2})(?::(\d{1,2}))?)?$/);
            if (m) return doisDig(m[1]) + doisDig(m[2]) + m[3] + (m[4] ? doisDig(m[4]) + doisDig(m[5]) + (m[6] ? doisDig(m[6]) : '') : '');
            m = t.match(/^(\d{4})-(\d{2})-(\d{2})(?:[ T]+(\d{1,2}):(\d{2})(?::(\d{2}))?)?/);
            if (m) return m[3] + m[2] + m[1] + (m[4] ? doisDig(m[4]) + m[5] + (m[6] || '') : '');
            return null;
        }
        function aplicarMascara(e) {
            if (!mascarada()) return;
            const v = editor.value;
            const colado = /^insertFrom(Paste|Drop)/.test((e && e.inputType) || '') ? numerosColados(v) : null;
            const antes = v.slice(0, editor.selectionStart).replace(/\D/g, '');
            let depois = v.slice(editor.selectionStart).replace(/\D/g, '');
            // Data já completa: o número digitado no meio substitui o seguinte.
            if (antes.length + depois.length > 14) depois = depois.slice(antes.length + depois.length - 14);
            const novo = comMascara(colado !== null ? colado : antes + depois);
            if (novo === v) return;
            // O cursor fica depois do mesmo número de dígitos que tinha antes dele.
            const n0 = colado !== null ? Infinity : antes.length;
            let p = 0;
            for (let n = 0; p < novo.length && n < n0; p++) if (/\d/.test(novo[p])) n++;
            editor.value = novo;
            editor.setSelectionRange(p, p);
        }
        editor.addEventListener('keydown', e => {
            if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); fechar(false); return; }
            if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); const td = celula; fechar(true); mover(td, 1, 0); return; }
            if (e.key === 'Tab') { e.preventDefault(); const td = celula; fechar(true); mover(td, 0, e.shiftKey ? -1 : 1); return; }
            // Na máscara, apagar pula o separador e apaga o número ao lado.
            if ((e.key === 'Backspace' || e.key === 'Delete') && mascarada() && editor.selectionStart === editor.selectionEnd) {
                const v = editor.value;
                let p = editor.selectionStart;
                if (e.key === 'Backspace') while (p > 0 && /\D/.test(v[p - 1])) p--;
                else while (p < v.length && /\D/.test(v[p])) p++;
                editor.setSelectionRange(p, p);
            }
        });
        editor.addEventListener('input', e => { aplicarMascara(e); ajustarAltura(); });
        editor.addEventListener('blur', () => fechar(true));

        function novaLinha(valores, depoisDe, origem) {
            const tr = document.createElement('tr');
            tr.dataset.tmp = 't' + (++tmpSeq);
            if (origem) tr.dataset.origem = origem;
            tr.className = 'nova';
            const rn = document.createElement('td');
            rn.className = 'rn';
            if (acoesTpl) rn.appendChild(acoesTpl.content.cloneNode(true));
            tr.appendChild(rn);
            cols.forEach((c, i) => {
                const td = document.createElement('td');
                if (c.calc) td.className = 'calc';
                else if (c.ext) { td.className = 'bloq'; td.title = 'Vem do WMS pela AE: grave a linha e edite depois.'; }
                else if (valores && valores[i]) { td.textContent = valores[i]; td.dataset.v = valores[i]; }
                tr.appendChild(td);
            });
            const vazio = $('tr:not([data-id]):not([data-tmp])', tbody);
            if (vazio) vazio.remove();
            if (depoisDe) depoisDe.after(tr); else tbody.appendChild(tr);
            atualizar();
            return tr;
        }
        function duplicar(tr) {
            fechar(true);
            const vals = celulas(tr).map((td, i) => (cols[i].calc || cols[i].ext ? '' : valor(td)));
            novaLinha(vals, tr, tr.dataset.id || tr.dataset.origem || '').scrollIntoView({ block: 'nearest' });
        }
        function excluir(tr) {
            fechar(true);
            if (tr.dataset.tmp) { tr.remove(); atualizar(); return; }
            const marcar = !tr.classList.contains('excluida');
            tr.classList.toggle('excluida', marcar);
            const b = $('[data-del]', tr);
            if (b) b.title = marcar ? 'Desfazer exclusão' : 'Excluir linha';
            atualizar();
        }

        // Adiantada → No prazo: as células ADIANTADA da Situação tempo
        // entrega/tratativa de todas as linhas do mês (também as escondidas
        // pelo filtro) ficam NO PRAZO, pendentes até Gravar alterações, como
        // a edição à mão de cada célula.
        function adiantadaNoPrazo() {
            fechar(true);
            const i = cols.findIndex(c => c.key === 'situacaoTempoEntregaTratativa');
            if (i < 0) return;
            let n = 0;
            linhas().forEach(tr => {
                const td = tr.cells[i + 1];
                if (tr.classList.contains('excluida') || !td || fixa(td)) return;
                if (valor(td).trim().toUpperCase() === 'ADIANTADA') { setValor(td, 'NO PRAZO'); n++; }
            });
            if (n) showToast(n + ' registro(s) ADIANTADA trocado(s) para NO PRAZO. Confira e clique em Gravar alterações.');
            else showToast('Nenhum registro ADIANTADA neste mês.', 'warning');
        }

        function setEditando(on) {
            if (!on && pendentes() > 0) {
                if (!window.confirm('Há alterações não gravadas. Sair da edição e descartá-las?')) return;
                saindo = true;
                location.replace(base + '?c=' + encodeURIComponent(comp) + extra);
                return;
            }
            fechar(false);
            editando = on;
            box.classList.toggle('editando', on);
            btnEditar.setAttribute('aria-pressed', on ? 'true' : 'false');
            $('span', btnEditar).textContent = on ? 'Sair da edição' : 'Habilitar edição';
            atualizar();
        }

        async function gravar() {
            fechar(true);
            const edicoes = [], novas = [], exclusoes = [];
            linhas().forEach(tr => {
                if (tr.dataset.tmp) {
                    const valores = {};
                    celulas(tr).forEach((td, i) => {
                        const v = valor(td);
                        if (!cols[i].calc && !cols[i].ext && v.trim() !== '') valores[cols[i].key] = v;
                    });
                    let p = tr.previousElementSibling;
                    while (p && !p.dataset.id) p = p.previousElementSibling;
                    novas.push({ tmp: tr.dataset.tmp, apos: p ? Number(p.dataset.id) : 0, origem: Number(tr.dataset.origem || 0), valores });
                } else if (tr.classList.contains('excluida')) {
                    exclusoes.push({ id: Number(tr.dataset.id), versao: Number(tr.dataset.versao) });
                } else {
                    celulas(tr).forEach((td, i) => {
                        if (td.classList.contains('mudou')) edicoes.push({ id: Number(tr.dataset.id), campo: cols[i].key, valor: td.dataset.v, orig: td.dataset.o });
                    });
                }
            });
            if (!edicoes.length && !novas.length && !exclusoes.length) { showToast('Nenhuma alteração pendente.'); return; }
            if (exclusoes.length && !window.confirm(exclusoes.length + ' linha(s) serão excluídas definitivamente (os valores ficam guardados na auditoria). Gravar?')) return;
            gravando = true;
            atualizar();
            $('span', btnGravar).textContent = 'Gravando…';
            let resp = null;
            try {
                const r = await fetch(endpoint, {
                    method: 'POST', credentials: 'same-origin',
                    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': CSRF, 'X-Client-Id': CLIENT_ID },
                    body: JSON.stringify({ comp, visao: box.dataset.visao || '', edicoes, novas, exclusoes }),
                });
                resp = await r.json().catch(() => null);
            } catch (err) { resp = null; }
            gravando = false;
            $('span', btnGravar).textContent = 'Gravar alterações';
            if (resp && resp.ok) {
                saindo = true;
                location.replace(urlMes()); // o aviso vem num cookie, não na URL
                return;
            }
            mostrarErros(resp);
            atualizar();
        }

        function mostrarErros(resp) {
            $$('.erro', tabela).forEach(el => el.classList.remove('erro'));
            const itens = [];
            let primeiro = null;
            ((resp && resp.erros) || []).forEach(er => {
                const tr = er.id ? $('tr[data-id="' + er.id + '"]', tbody) : $('tr[data-tmp="' + sel(er.tmp || '') + '"]', tbody);
                if (!tr) return;
                tr.classList.remove('filtrada'); // o erro precisa ficar à vista, mesmo fora do filtro
                let alvo = tr, nomeCol = '';
                const i = er.campo ? cols.findIndex(c => c.key === er.campo) : -1;
                if (i >= 0) {
                    alvo = tr.cells[i + 1];
                    alvo.classList.add('erro');
                    alvo.title = er.msg;
                    nomeCol = cols[i].nome;
                } else {
                    tr.classList.add('erro');
                    tr.cells[0].title = er.msg;
                }
                primeiro = primeiro || alvo;
                const n = $('.n', tr);
                itens.push((tr.dataset.tmp ? 'Linha nova' : 'Linha ' + (n ? n.textContent : '')) + (nomeCol ? ' · ' + nomeCol : '') + ': ' + er.msg);
            });
            errosEl.textContent = '';
            const titulo = document.createElement('div');
            titulo.className = 'font-semibold';
            titulo.textContent = (resp && resp.msg) || 'Não foi possível gravar. Verifique a conexão e tente de novo; nada foi gravado.';
            errosEl.appendChild(titulo);
            if (itens.length) {
                const ul = document.createElement('ul');
                ul.className = 'mt-1 list-disc pl-4';
                itens.slice(0, 12).forEach(t => { const li = document.createElement('li'); li.textContent = t; ul.appendChild(li); });
                if (itens.length > 12) { const li = document.createElement('li'); li.textContent = '… e mais ' + (itens.length - 12) + '.'; ul.appendChild(li); }
                errosEl.appendChild(ul);
            }
            errosEl.hidden = false;
            if (primeiro) primeiro.scrollIntoView({ block: 'center', inline: 'nearest' });
        }

        tabela.addEventListener('click', e => {
            const fb = e.target.closest('[data-filtro]');
            if (fb) { abrirFiltro(fb.closest('th')); return; }
            const dup = e.target.closest('[data-dup]');
            const del = e.target.closest('[data-del]');
            if (dup) { duplicar(dup.closest('tr')); return; }
            if (del) { excluir(del.closest('tr')); return; }
            const td = e.target.closest('td');
            if (td && editando) abrir(td);
        });
        box.addEventListener('click', e => {
            const b = e.target.closest('[data-acao]');
            if (!b) return;
            const acao = b.dataset.acao;
            if (acao === 'editar') setEditando(!editando);
            else if (acao === 'nova') {
                fechar(true);
                const tr = novaLinha(null, null, '');
                tr.scrollIntoView({ block: 'nearest' });
                abrir($$('td', tr).find(td => !fixa(td)));
            } else if (acao === 'adiantada') adiantadaNoPrazo();
            else if (acao === 'descartar') {
                if (!pendentes() || window.confirm('Descartar todas as alterações pendentes?')) { saindo = true; location.replace(urlMes()); }
            } else if (acao === 'gravar') gravar();
            else if (acao === 'recarregar') { saindo = true; location.replace(urlMes()); }
            else if (acao === 'limpar-filtros') { filtros.clear(); fecharFiltro(); aplicarFiltros(); }
        });
        window.addEventListener('beforeunload', e => {
            if (!saindo && pendentes() > 0) { e.preventDefault(); e.returnValue = ''; }
        });

        // Alteração de outra pessoa neste mês: avisa, sem mexer no que está pendente.
        onLive(data => {
            if (!data || (data.comps || []).indexOf(comp) === -1) return;
            velhoEl.textContent = 'Este mês foi alterado por ' + (data.by || 'outra pessoa') + (data.at ? ' às ' + data.at : '') +
                '. O que você tem pendente continua aqui; ao gravar, as células em conflito serão apontadas.';
            const b = document.createElement('button');
            b.type = 'button';
            b.className = 'btn btn-sm ml-2';
            b.dataset.acao = 'recarregar';
            b.textContent = pendentes() ? 'Descartar e recarregar' : 'Recarregar';
            velhoEl.appendChild(b);
            velhoEl.hidden = false;
        });

        // ── Filtro por coluna, como o AutoFiltro do Excel ──
        // Só esconde linhas na tela: edição, gravação e alterações pendentes
        // continuam valendo para todas. O filtro vale na hora em que é
        // aplicado (uma célula editada depois não some da tela). Os filtros
        // de cada mês ficam na aba do navegador e voltam depois de gravar.
        const ths = $$('thead th[data-key]', tabela);
        const contagemEl = $('[data-contagem]', box);
        const btnLimparFiltros = $('[data-acao="limpar-filtros"]', box);
        const filtros = new Map(); // índice da coluna → Set dos valores aceitos
        const chaveSessao = (box.dataset.filtros || 'aslam-dados-filtros:') + comp;
        const MAX_ITENS = 1500;    // itens desenhados na lista; a busca refina
        const coll = new Intl.Collator('pt-BR', { numeric: true, sensitivity: 'base' });
        const semAcento = t => t.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();
        let painel = null;

        const valorFiltro = (tr, i) => valor(tr.cells[i + 1]).trim();
        function passa(tr, ignorar) {
            for (const [i, aceitos] of filtros) {
                if (i !== ignorar && !aceitos.has(valorFiltro(tr, i))) return false;
            }
            return true;
        }
        function aplicarFiltros() {
            const todas = linhas();
            let visiveis = 0;
            todas.forEach(tr => {
                const ok = passa(tr, -1);
                tr.classList.toggle('filtrada', !ok);
                if (ok) visiveis++;
            });
            ths.forEach((th, i) => th.classList.toggle('filtrado', filtros.has(i)));
            contagemEl.textContent = filtros.size ? visiveis + ' de ' + todas.length + ' linha(s)' : todas.length + ' linha(s)';
            btnLimparFiltros.hidden = !filtros.size;
            try {
                if (filtros.size) {
                    const salvo = {};
                    filtros.forEach((aceitos, i) => { salvo[cols[i].key] = Array.from(aceitos); });
                    sessionStorage.setItem(chaveSessao, JSON.stringify(salvo));
                } else sessionStorage.removeItem(chaveSessao);
            } catch (err) { /* sem sessionStorage: o filtro só não volta depois de recarregar */ }
        }

        // Ordem dos valores na lista: datas e números pelo valor, o resto
        // em ordem alfabética; as células vazias por último.
        function chaveOrdem(v, tipo) {
            if (tipo === 'data') {
                const m = v.match(/^(\d{1,2})\/(\d{1,2})\/(\d{4})(?:\s+(\d{1,2}):(\d{2})(?::(\d{2}))?)?/);
                if (m) return m[3] + m[2].padStart(2, '0') + m[1].padStart(2, '0') + (m[4] || '0').padStart(2, '0') + (m[5] || '00') + (m[6] || '00');
            } else if (tipo === 'num') {
                let t = v.replace(/[^\d,.\-]/g, '');
                if (t.indexOf(',') >= 0) t = t.replace(/\./g, '').replace(',', '.');
                const n = parseFloat(t);
                if (!isNaN(n)) return n;
            }
            return null;
        }
        function ordenar(valores, tipo) {
            const k = new Map(valores.map(v => [v, chaveOrdem(v, tipo)]));
            return valores.sort((a, b) => {
                if (a === '' || b === '') return a === '' ? (b === '' ? 0 : 1) : -1;
                const ka = k.get(a), kb = k.get(b);
                if (ka !== null && kb !== null) return ka < kb ? -1 : ka > kb ? 1 : 0;
                if (ka !== null || kb !== null) return ka !== null ? -1 : 1;
                return coll.compare(a, b);
            });
        }

        function fecharFiltro() {
            if (!painel) return;
            painel.el.remove();
            painel.btn.setAttribute('aria-expanded', 'false');
            painel = null;
        }
        function abrirFiltro(th) {
            const i = ths.indexOf(th);
            if (i < 0) return;
            if (painel && painel.i === i) { fecharFiltro(); return; }
            fecharFiltro();
            fechar(true);
            const btn = $('[data-filtro]', th);
            // A lista traz os valores das linhas que passam nos OUTROS filtros.
            const qtd = new Map();
            linhas().forEach(tr => {
                if (!passa(tr, i)) return;
                const v = valorFiltro(tr, i);
                qtd.set(v, (qtd.get(v) || 0) + 1);
            });
            const valores = ordenar(Array.from(qtd.keys()), th.dataset.tipo);
            const atuais = filtros.get(i);
            const marcado = new Map(valores.map(v => [v, atuais ? atuais.has(v) : true]));

            const el = document.createElement('div');
            el.className = 'dados-filtro-painel';
            el.setAttribute('role', 'dialog');
            el.setAttribute('aria-label', 'Filtrar ' + cols[i].nome);
            el.innerHTML = '<div class="dfp-tit"></div>' +
                '<input type="search" class="edit-input dfp-busca" placeholder="Pesquisar" aria-label="Pesquisar valores">' +
                '<label class="dfp-item dfp-todos"><input type="checkbox"><span>(Selecionar tudo)</span></label>' +
                '<div class="dfp-lista"></div><div class="dfp-nota"></div>' +
                '<div class="dfp-acoes"><button type="button" class="btn btn-sm" data-f="limpar">Limpar</button><span class="dfp-esp"></span>' +
                '<button type="button" class="btn btn-sm" data-f="cancelar">Cancelar</button>' +
                '<button type="button" class="btn btn-sm btn-accent" data-f="aplicar">Aplicar</button></div>';
            $('.dfp-tit', el).textContent = cols[i].nome;
            const busca = $('.dfp-busca', el), lista = $('.dfp-lista', el), nota = $('.dfp-nota', el);
            const todos = $('.dfp-todos input', el), btnAplicar = $('[data-f="aplicar"]', el);

            const naBusca = () => {
                const q = semAcento(busca.value.trim());
                return q ? valores.filter(v => semAcento(v === '' ? '(vazias)' : v).indexOf(q) >= 0) : valores;
            };
            function marcarTodos() {
                const vs = naBusca();
                const n = vs.filter(v => marcado.get(v)).length;
                todos.checked = vs.length > 0 && n === vs.length;
                todos.indeterminate = n > 0 && n < vs.length;
                btnAplicar.disabled = n === 0;
            }
            function desenhar() {
                const vs = naBusca();
                const frag = document.createDocumentFragment();
                vs.slice(0, MAX_ITENS).forEach(v => {
                    const lb = document.createElement('label');
                    lb.className = 'dfp-item';
                    const cb = document.createElement('input');
                    cb.type = 'checkbox';
                    cb.checked = marcado.get(v);
                    cb.addEventListener('change', () => { marcado.set(v, cb.checked); marcarTodos(); });
                    const tx = document.createElement('span');
                    tx.textContent = v === '' ? '(Vazias)' : v;
                    tx.title = tx.textContent;
                    if (v === '') tx.className = 'dfp-vazio';
                    const n = document.createElement('em');
                    n.textContent = qtd.get(v);
                    lb.append(cb, tx, n);
                    frag.appendChild(lb);
                });
                lista.textContent = '';
                lista.appendChild(frag);
                nota.textContent = vs.length > MAX_ITENS ? 'Mostrando ' + MAX_ITENS + ' de ' + vs.length + ' valores: pesquise para refinar.' :
                    (vs.length ? '' : 'Nenhum valor encontrado.');
                marcarTodos();
            }
            function aplicar() {
                const q = busca.value.trim();
                // Com busca, valem só os itens encontrados e marcados (como no Excel).
                const aceitos = new Set((q ? naBusca() : valores).filter(v => marcado.get(v)));
                if (!aceitos.size) return;
                if (!q && aceitos.size === valores.length) filtros.delete(i);
                else filtros.set(i, aceitos);
                fecharFiltro();
                aplicarFiltros();
            }
            todos.addEventListener('change', () => { naBusca().forEach(v => marcado.set(v, todos.checked)); desenhar(); });
            busca.addEventListener('input', debounce(desenhar, 120));
            el.addEventListener('click', e => {
                const b = e.target.closest('[data-f]');
                if (!b) return;
                if (b.dataset.f === 'aplicar') aplicar();
                else if (b.dataset.f === 'cancelar') { fecharFiltro(); btn.focus(); }
                else if (b.dataset.f === 'limpar') { filtros.delete(i); fecharFiltro(); aplicarFiltros(); btn.focus(); }
            });
            el.addEventListener('keydown', e => {
                if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); fecharFiltro(); btn.focus(); }
                else if (e.key === 'Enter' && e.target === busca) { e.preventDefault(); aplicar(); }
            });

            painel = { el, btn, i };
            btn.setAttribute('aria-expanded', 'true');
            document.body.appendChild(el);
            desenhar();
            posicionarFiltro();
            busca.focus();
        }
        // O painel acompanha o funil quando a tabela rola; se o funil sair
        // da área visível da tabela, o painel fecha.
        function posicionarFiltro() {
            if (!painel) return;
            const r = painel.btn.getBoundingClientRect(), area = scroll.getBoundingClientRect();
            if (r.right < area.left || r.left > area.right) { fecharFiltro(); return; }
            const el = painel.el, w = el.offsetWidth, h = el.offsetHeight;
            el.style.left = Math.max(8, Math.min(r.right - w, window.innerWidth - w - 8)) + 'px';
            el.style.top = Math.max(8, Math.min(r.bottom + 4, window.innerHeight - h - 8)) + 'px';
        }
        document.addEventListener('mousedown', e => {
            if (painel && !painel.el.contains(e.target) && !e.target.closest('[data-filtro]')) fecharFiltro();
        });
        scroll.addEventListener('scroll', posicionarFiltro, { passive: true });
        window.addEventListener('resize', posicionarFiltro);

        try {
            const salvo = JSON.parse(sessionStorage.getItem(chaveSessao) || 'null');
            if (salvo && typeof salvo === 'object') Object.keys(salvo).forEach(k => {
                const i = cols.findIndex(c => c.key === k);
                if (i >= 0 && Array.isArray(salvo[k])) filtros.set(i, new Set(salvo[k].map(String)));
            });
        } catch (err) { /* sessionStorage indisponível ou corrompido: começa sem filtro */ }
        if (filtros.size) aplicarFiltros();

        if (box.hasAttribute('data-editar') && btnEditar) setEditando(true);
        atualizar();
    }

    // ═════════════════════════════════════════════════════════
    //  MAPA DE ENTREGAS
    //  O servidor desenha tudo; aqui ficam a métrica escolhida nos
    //  indicadores, o estado selecionado (com zoom), as dicas, o
    //  contador das diárias e a recarga ao vivo.
    // ═════════════════════════════════════════════════════════
    // raiz: o .mpa da tela do mapa ou o do mapa da viagem sobre o painel
    // (Ctrl+Alt+Q); sinal: o fechamento dele (os ouvintes do documento e o
    // relógio das diárias saem junto).
    function initMapa(raiz, sinal) {
        const tip = raiz && $('#mpaTip', raiz);
        if (!raiz || !tip) return;
        const ouvir = (alvo, tipo, fn, captura) => alvo.addEventListener(tipo, fn, { capture: !!captura, signal: sinal });
        const fixar = raiz.hasAttribute('data-mpa-fixar'); // mapa da viagem: o balão do caminhão fica aberto
        const brl = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL' });
        const temUF = (lista, uf) => (' ' + (lista || '') + ' ').indexOf(' ' + uf + ' ') >= 0;
        let metrica = '';
        let uf = '';
        let atual = null;   // elemento sob o mouse
        let fixo = null;    // dica presa por clique/toque
        let fixoBusca = false; // a dica presa foi aberta pela busca

        // ── Diárias correndo: o valor cresce a cada segundo ──
        function contarDiarias() {
            const agora = Date.now();
            const valor = el => Math.max(0, (agora - Number(el.dataset.ini)) / 3600000) * Number(el.dataset.ph);
            $$('[data-ini][data-ph]', raiz).forEach(el => { el.textContent = brl.format(valor(el)); });
            const total = $('[data-mpa-diarias]', raiz);
            if (total) {
                let soma = 0;
                $$('template[id^="mpa-v-"]', raiz).forEach(t => {
                    const el = t.content.querySelector('[data-ini][data-ph]');
                    if (el) soma += valor(el);
                });
                total.textContent = brl.format(soma);
            }
        }

        // ── Dica ──
        function conteudo(el) {
            const id = el.dataset.v != null ? 'mpa-v-' + el.dataset.v : 'mpa-uf-' + el.dataset.uf;
            const t = document.getElementById(id);
            return t ? t.content.cloneNode(true) : null;
        }
        function posicionar(x, y) {
            const r = tip.getBoundingClientRect();
            const m = 12;
            let left = x + 16, top = y + 16;
            if (left + r.width > innerWidth - m) left = Math.max(m, x - r.width - 16);
            // Sem espaço abaixo: acima do ponto (sem cobrir o caminhão); sem
            // espaço nem acima, encosta na borda de baixo.
            if (top + r.height > innerHeight - m) top = y - r.height - 16 >= m ? y - r.height - 16 : Math.max(m, innerHeight - r.height - m);
            tip.style.left = left + 'px';
            tip.style.top = top + 'px';
        }
        function mostrar(el, x, y) {
            const c = conteudo(el);
            if (!c) return;
            tip.replaceChildren(c);
            tip.hidden = false;
            tip.style.visibility = '';
            contarDiarias();
            if (x == null) {
                const r = el.getBoundingClientRect();
                x = r.left + r.width / 2;
                y = r.top + r.height / 2;
            }
            posicionar(x, y);
        }
        function esconder() { tip.hidden = true; tip.style.visibility = ''; tip.replaceChildren(); }
        function focar(v, on) {
            $$('.mpa-truck[data-v="' + v + '"]', raiz).forEach(el => el.classList.toggle('foco', on));
        }
        const alvo = t => (t && t.closest) ? t.closest('.mpa-truck, .mpa-svg path.tem') : null;
        function sair() {
            if (atual && atual.dataset.v != null) focar(atual.dataset.v, false);
            atual = null;
            if (!fixo) esconder();
        }
        function entrar(a, x, y) {
            if (a === atual) return;
            sair();
            if (!a || fixo) return;
            atual = a;
            mostrar(a, x, y);
            if (a.dataset.v != null) focar(a.dataset.v, true);
        }
        function soltar() {
            if (!fixo) return;
            fixo.classList.remove('foco');
            fixo = null;
            fixoBusca = false;
            esconder();
            rotuloBusca();
        }

        // ── Métrica (indicadores) e estado selecionado ──
        function setMetrica(m) {
            metrica = m || '';
            const palco = $('.mpa-palco', raiz);
            if (palco) palco.dataset.metrica = metrica;
            // As divisões do No cliente (Aguardando, Descarregando) também são
            // métricas: o card delas fica aceso junto.
            $$('.mpa-kpi', raiz).forEach(b => {
                const on = b.dataset.metrica === metrica || (!!metrica && !!b.querySelector('[data-mpa-sub="' + metrica + '"]'));
                b.classList.toggle('on', on);
                b.setAttribute('aria-pressed', on ? 'true' : 'false');
            });
            $$('[data-mpa-sub]', raiz).forEach(b => {
                const on = b.dataset.mpaSub === metrica;
                b.classList.toggle('on', on);
                b.setAttribute('aria-pressed', on ? 'true' : 'false');
            });
            $$('.mpa-truck', raiz).forEach(t => t.classList.toggle('apagado', !!metrica && t.dataset.st !== metrica && t.dataset.sub !== metrica));
            $$('.mpa-uf', raiz).forEach(l => {
                const q = l.getAttribute(metrica ? 'data-q-' + metrica : 'data-q') || '0';
                $('b', l).textContent = q;
                l.style.opacity = q === '0' ? '0' : '';
            });
            contarBusca();
        }
        function setUF(u) {
            const palco = $('.mpa-palco', raiz);
            if (!palco) return;
            uf = u && document.getElementById('mpa-uf-' + u) ? u : '';
            palco.classList.toggle('com-uf', !!uf);
            $$('.mpa-svg path', raiz).forEach(p => p.classList.toggle('sel', p.dataset.uf === uf));
            $$('.mpa-uf', raiz).forEach(l => l.classList.toggle('sel', l.dataset.uf === uf));
            $$('.mpa-truck', raiz).forEach(t => t.classList.toggle('fora', !!uf && !temUF(t.dataset.ufs, uf)));
            const bt = $('[data-mpa-brasil]', raiz);
            if (bt) bt.hidden = !uf;
            contarBusca();
            zoom();
        }
        // Aproxima o estado (e os caminhões dele): o mapa escala, os
        // caminhões e rótulos se compensam (--z) e se espalham.
        function zoom() {
            const palco = $('.mpa-palco', raiz);
            const z = $('.mpa-zoom', raiz);
            const svg = $('.mpa-svg', raiz);
            if (!palco || !z || !svg) return;
            const path = uf ? $('.mpa-svg path[data-uf="' + uf + '"]', raiz) : null;
            if (!path) { z.style.transform = ''; z.style.setProperty('--z', '1'); return; }
            const vb = svg.viewBox.baseVal;
            const [x0, y0, x1, y1] = path.dataset.bb.split(' ').map(Number);
            const W = z.offsetWidth, H = z.offsetHeight, PW = palco.clientWidth, PH = palco.clientHeight;
            const bw = Math.max(1, (x1 - x0) / vb.width * W), bh = Math.max(1, (y1 - y0) / vb.height * H);
            const k = Math.max(1, Math.min(5, 0.82 * Math.min(PW / bw, PH / bh)));
            const cx = (x0 + x1) / 2 / vb.width * W, cy = (y0 + y1) / 2 / vb.height * H;
            z.style.setProperty('--z', String(k));
            z.style.transform = 'translate(' + (PW / 2 - z.offsetLeft - k * cx) + 'px,' + (PH / 2 - z.offsetTop - k * cy) + 'px) scale(' + k + ')';
        }

        // ── Busca: destaca os caminhões que batem com todos os termos (sem
        //    acento e sem maiúsculas; placa com ou sem hífen); os outros
        //    ficam apagados. O primeiro encontrado abre o balão da viagem;
        //    Enter / Shift+Enter (ou as setas) passam para o próximo e o
        //    anterior. Vale para a troca de mês/semana e a recarga. ──
        let busca = '';
        let achados = [];     // caminhões encontrados à vista, um por viagem
        let iBusca = 0;       // o que está com o balão aberto
        let buscaFoco = null; // posição do cursor quando a recarga troca o mapa
        const norm = s => (s || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
        const compacto = s => s.replace(/[^a-z0-9|]/g, '');
        // reabrir: undefined abre o primeiro; na recarga, a chave (data-busca)
        // do caminhão que estava com o balão, ou null se não havia balão.
        function setBusca(q, reabrir) {
            busca = q || '';
            const termos = norm(busca).split(/\s+/).filter(Boolean);
            const input = $('#mpaBusca', raiz);
            if (input && input.value !== busca) input.value = busca;
            const limpar = $('[data-mpa-busca-limpar]', raiz);
            if (limpar) limpar.classList.toggle('show', !!busca);
            const palco = $('.mpa-palco', raiz);
            if (palco) palco.classList.toggle('com-busca', termos.length > 0);
            $$('.mpa-truck', raiz).forEach(t => {
                if (t._busca == null) { t._busca = norm(t.dataset.busca); t._buscaC = compacto(t._busca); }
                const ok = termos.length > 0 && termos.every(x => t._busca.includes(x) || (compacto(x) !== '' && t._buscaC.includes(compacto(x))));
                t.classList.toggle('achado', ok);
            });
            contarBusca();
            if (!termos.length || !achados.length) { if (fixoBusca) soltar(); return; }
            if (reabrir === null) return;
            const i = reabrir ? achados.findIndex(t => t.dataset.busca === reabrir) : -1;
            abrirBusca(i >= 0 ? i : 0, false);
        }
        // Os caminhões encontrados à vista (o status escolhido e o estado
        // aproximado também apagam caminhões). Se o do balão saiu de vista,
        // o balão passa para o primeiro que ficou.
        function contarBusca() {
            const vistos = new Set();
            achados = $$('.mpa-truck.achado:not(.apagado):not(.fora)', raiz).filter(t => !vistos.has(t.dataset.v) && vistos.add(t.dataset.v));
            if (iBusca >= achados.length) iBusca = 0;
            if (fixoBusca && achados.indexOf(fixo) < 0) {
                if (achados.length) abrirBusca(0, false); else soltar();
            }
            rotuloBusca();
        }
        function rotuloBusca() {
            const n = $('[data-mpa-busca-n]', raiz);
            const nav = $('[data-mpa-busca-nav]', raiz);
            const k = busca.trim() ? achados.length : 0;
            if (nav) nav.hidden = k < 2;
            if (!n) return;
            if (!busca.trim()) n.textContent = '';
            else if (!k) n.textContent = 'Nenhum veículo encontrado';
            else if (k === 1) n.innerHTML = '<b>1</b> veículo';
            else n.innerHTML = fixoBusca ? '<b>' + (iBusca + 1) + '</b> de ' + k + ' veículos' : '<b>' + k + '</b> veículos';
        }
        // Abre o balão do i-ésimo caminhão encontrado (preso, como no clique).
        // Caminhão fora da tela (no celular o mapa fica abaixo da busca):
        // enquanto se digita, a página não rola, mas o balão já fica aberto e
        // aparece quando o caminhão entra na tela (seguir); Enter, as setas, a
        // contagem e o destaque (AE em vermelho, notificação) rolam até ele.
        function abrirBusca(i, rolar) {
            if (!achados.length) return;
            iBusca = (i + achados.length) % achados.length;
            const cam = achados[iBusca];
            if (rolar && !naTela(cam)) cam.scrollIntoView({ block: 'center', inline: 'nearest' });
            if (atual && atual.dataset.v != null) focar(atual.dataset.v, false);
            atual = null;
            if (fixo) fixo.classList.remove('foco');
            fixo = cam;
            fixoBusca = true;
            cam.classList.add('foco');
            mostrar(cam);
            seguir();
            rotuloBusca();
        }
        function andarBusca(passo) { abrirBusca(fixoBusca ? iBusca + passo : iBusca, true); }
        function naTela(el) {
            const r = el.getBoundingClientRect();
            return r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth;
        }
        // O balão preso acompanha o caminhão quando a página rola ou muda de
        // tamanho; some enquanto o caminhão está fora da tela.
        function seguir() {
            if (!fixo || tip.hidden) return;
            const r = fixo.getBoundingClientRect();
            tip.style.visibility = naTela(fixo) ? '' : 'hidden';
            posicionar(r.left + r.width / 2, r.top + r.height / 2);
        }
        let seguindo = false;
        ouvir(window, 'scroll', () => {
            if (seguindo || !fixo) return;
            seguindo = true;
            requestAnimationFrame(() => { seguindo = false; seguir(); });
        }, true);
        raiz.addEventListener('input', e => { if (e.target.id === 'mpaBusca') setBusca(e.target.value); });
        // Notificação de chegada (sino do mapa): a viagem da nota fica em
        // destaque, como na busca pela AE (sem status nem estado escolhido).
        // As AEs em vermelho (Posição sem atualização) fazem o mesmo.
        ouvir(document, 'mapa-destacar', e => {
            const ae = (e.detail && e.detail.ae) || '';
            if (!ae) return;
            if (metrica) setMetrica('');
            if (uf) setUF('');
            setBusca(ae);
            if (achados.length) abrirBusca(0, true); // rola até o caminhão (no celular o mapa fica abaixo)
            else {
                const qual = e.detail.doc ? 'da nota ' + e.detail.doc + ' (AE ' + ae + ')' : 'da AE ' + ae;
                showToast('A viagem ' + qual + ' não está mais no mapa: já entregue e concluída na OpenTech, fora do período ou de um mercado desmarcado.', 'warning');
            }
        });
        raiz.addEventListener('keydown', e => {
            // O card No cliente é um div (tem os botões Aguardando e
            // Descarregando dentro): Enter e espaço funcionam como no botão.
            if (e.target.matches && e.target.matches('div.mpa-kpi[role="button"]') && (e.key === 'Enter' || e.key === ' ')) {
                e.preventDefault();
                setMetrica(e.target.dataset.metrica === metrica ? '' : e.target.dataset.metrica);
                return;
            }
            if (e.target.id !== 'mpaBusca') return;
            if (e.key === 'Escape' && busca) { e.stopPropagation(); setBusca(''); }
            else if (e.key === 'Enter') { e.preventDefault(); andarBusca(e.shiftKey ? -1 : 1); }
        });
        ouvir(document, 'htmx:beforeSwap', e => {
            const input = $('#mpaBusca', raiz);
            buscaFoco = input && document.activeElement === input && e.detail.target && e.detail.target.id === 'mapa'
                ? [input.selectionStart, input.selectionEnd] : null;
        });

        // ── Recarga (MI/ME e ao fim de cada consulta à OpenTech) ──
        // No mapa da viagem, o balão do caminhão abre sozinho (preso, como
        // no clique), também depois de cada recarga.
        function fixarCaminhao() {
            const cam = $('.mpa-truck', raiz);
            if (!cam) return;
            fixo = cam;
            fixoBusca = false;
            cam.classList.add('foco');
            mostrar(cam);
        }
        function preparar() {
            const reabrir = fixoBusca && fixo ? fixo.dataset.busca : null;
            atual = null;
            fixo = null;
            fixoBusca = false;
            esconder();
            setMetrica(metrica);
            setUF(uf);
            setBusca(busca, reabrir);
            if (fixar) fixarCaminhao();
            if (buscaFoco) {
                const input = $('#mpaBusca', raiz);
                if (input) { input.focus(); input.setSelectionRange(buscaFoco[0], buscaFoco[1]); }
                buscaFoco = null;
            }
            contarDiarias();
        }
        // URL do mapa com o mercado (MI/ME) da tela. MI e ME marcados são o
        // padrão: só o desmarcado vai no endereço (=0).
        function urlMapa(c, mi, me) {
            const p = [];
            if (!(mi === undefined ? c.dataset.mi !== '0' : mi)) p.push('mi=0');
            if (!(me === undefined ? c.dataset.me !== '0' : me)) p.push('me=0');
            return '/mapa' + (p.length ? '?' + p.join('&') : '');
        }
        // MI / ME: o servidor refaz o mapa só com as entregas do mercado.
        raiz.addEventListener('change', e => {
            const cb = e.target.closest('[data-mpa-mercado]');
            const c = $('#mapa', raiz);
            if (!cb || !c) return;
            // Caixinha que o usuário não tem: o mercado fica sempre no mapa.
            const marcado = k => { const i = $('[data-mpa-mercado="' + k + '"]', raiz); return i ? i.checked : c.dataset[k] !== '0'; };
            const url = urlMapa(c, marcado('mi'), marcado('me'));
            raiz.classList.add('carregando');
            const fim = () => raiz.classList.remove('carregando');
            window.htmx.ajax('GET', url, { target: '#mapa', swap: 'outerHTML' }).then(() => { fim(); history.replaceState(null, '', url); }, fim);
        });
        // Com a aba escondida, a recarga espera a volta (uma só).
        let pendente = false;
        function recarregar() {
            const c = $('#mapa', raiz);
            if (!c) return;
            if (document.hidden) { pendente = true; return; }
            pendente = false;
            raiz.classList.add('carregando');
            const url = c.dataset.url || urlMapa(c); // o mapa da viagem recarrega pela rota dele
            const fim = () => raiz.classList.remove('carregando');
            window.htmx.ajax('GET', url, { target: '#mapa', swap: 'outerHTML' }).then(fim, fim);
        }
        // Relatório de Km (PDF): gerado no servidor com a última consulta à
        // OpenTech; o botão fica em "Gerando…" até o download (também depois
        // de o mapa recarregar no meio).
        let relKm = false;
        function marcarRelKm() {
            const b = $('[data-mpa-relatorio-km]', raiz);
            if (!b) return;
            b.disabled = relKm;
            b.classList.toggle('gerando', relKm);
            const s = b.querySelector('span');
            if (s) s.textContent = relKm ? 'Gerando…' : 'Relatório de Km';
        }
        async function relatorioKm() {
            if (relKm) return;
            relKm = true;
            marcarRelKm();
            try {
                const r = await fetch('/mapa/relatorio-km', { method: 'POST', headers: { 'X-CSRF-Token': CSRF }, credentials: 'same-origin' });
                if (!r.ok) { showToast((await r.text()) || 'Não foi possível gerar o relatório.', 'danger'); return; }
                const blob = await r.blob();
                const nome = (/filename="([^"]+)"/.exec(r.headers.get('Content-Disposition') || '') || [])[1] || 'relatorio-km.pdf';
                const url = URL.createObjectURL(blob);
                const a = document.createElement('a');
                a.href = url;
                a.download = nome;
                document.body.appendChild(a);
                a.click();
                a.remove();
                setTimeout(() => URL.revokeObjectURL(url), 10000);
                showToast('Relatório de Km baixado: ' + nome + '.');
            } catch (err) {
                showToast('Sem conexão com o servidor. Verifique a rede e tente de novo.', 'danger');
            } finally {
                relKm = false;
                marcarRelKm();
            }
        }
        // Tela cheia: a página do mapa vai para a tela inteira e só o card do
        // mapa fica (a recarga troca só o miolo, a tela cheia continua). Sem
        // a tela cheia do navegador (iPhone), ocupa a janela.
        function rotuloTelaCheia() {
            const b = $('[data-mpa-tela-cheia]', raiz);
            if (!b) return;
            const on = raiz.classList.contains('tela-cheia');
            b.title = on ? 'Sair da tela cheia [Esc]' : 'Tela cheia: só o mapa';
            b.setAttribute('aria-label', on ? 'Sair da tela cheia' : 'Tela cheia');
            b.setAttribute('aria-pressed', on ? 'true' : 'false');
        }
        function marcarTelaCheia(on) {
            raiz.classList.toggle('tela-cheia', on);
            rotuloTelaCheia();
            requestAnimationFrame(zoom);
        }
        function alternarTelaCheia() {
            const on = raiz.classList.contains('tela-cheia');
            if (!document.fullscreenEnabled) { marcarTelaCheia(!on); return; }
            if (document.fullscreenElement) document.exitFullscreen();
            else raiz.requestFullscreen().catch(() => marcarTelaCheia(true));
        }
        ouvir(document, 'fullscreenchange', () => marcarTelaCheia(document.fullscreenElement === raiz));
        ouvir(document, 'keydown', e => {
            if (e.key === 'Escape' && raiz.classList.contains('tela-cheia') && !document.fullscreenElement) marcarTelaCheia(false);
        });
        // Só quando o miolo do mapa foi trocado (MI/ME, recarga): no painel,
        // as recargas da tabela não mexem no mapa da viagem.
        let corpo = $('#mapa', raiz);
        ouvir(document, 'htmx:afterSettle', () => {
            const c = $('#mapa', raiz);
            if (!c || c === corpo) return;
            corpo = c;
            preparar();
            marcarRelKm();
            rotuloTelaCheia();
        });
        // O mapa recarrega só depois de cada consulta à OpenTech (o painel já
        // gravado e as posições lidas); edições à mão no painel aparecem na
        // consulta seguinte (ou ao recarregar a página).
        ouvir(document, 'consulta-terminada', () => recarregar());
        const relogio = setInterval(contarDiarias, 1000);
        if (sinal) sinal.addEventListener('abort', () => clearInterval(relogio));
        ouvir(document, 'visibilitychange', () => { if (!document.hidden && pendente) recarregar(); });
        ouvir(window, 'resize', debounce(zoom, 150));
        ouvir(window, 'resize', debounce(seguir, 700)); // depois da transição do zoom

        // ── Eventos ──
        raiz.addEventListener('mouseover', e => entrar(alvo(e.target), e.clientX, e.clientY));
        raiz.addEventListener('mousemove', e => { if (atual && !fixo && !tip.hidden) posicionar(e.clientX, e.clientY); });
        raiz.addEventListener('mouseleave', sair);
        raiz.addEventListener('focusin', e => { const a = alvo(e.target); if (a) entrar(a); });
        raiz.addEventListener('focusout', () => sair());
        raiz.addEventListener('scroll', () => { if (!fixo) sair(); }, true);
        raiz.addEventListener('click', e => {
            const t = e.target;
            const sub = t.closest('[data-mpa-sub]');
            if (sub) { setMetrica(sub.dataset.mpaSub === metrica ? '' : sub.dataset.mpaSub); return; }
            const kpi = t.closest('.mpa-kpi');
            if (kpi) { setMetrica(kpi.dataset.metrica === metrica ? '' : kpi.dataset.metrica); return; }
            const dest = t.closest('[data-mpa-destacar]');
            if (dest) { document.dispatchEvent(new CustomEvent('mapa-destacar', { detail: { ae: dest.dataset.mpaDestacar } })); return; }
            if (t.closest('[data-mpa-tela-cheia]')) { alternarTelaCheia(); return; }
            if (t.closest('[data-mpa-relatorio-km]')) { relatorioKm(); return; }
            if (t.closest('[data-mpa-busca-limpar]')) { setBusca(''); const i = $('#mpaBusca', raiz); if (i) i.focus(); return; }
            const ir = t.closest('[data-mpa-busca-ir]');
            if (ir) { andarBusca(Number(ir.dataset.mpaBuscaIr)); return; }
            if (t.closest('[data-mpa-busca-n]') && achados.length) { abrirBusca(iBusca, true); return; }
            if (t.closest('.mpa-busca-g')) return; // clicar na busca não fecha o balão
            if (t.closest('[data-mpa-brasil]')) { soltar(); setUF(''); return; }
            const cam = t.closest('.mpa-truck');
            if (cam) {
                // Clique/toque prende a dica (no celular não há "passar o mouse").
                const era = fixo === cam;
                soltar();
                if (!era) { fixo = cam; cam.classList.add('foco'); mostrar(cam); }
                return;
            }
            const p = t.closest('.mpa-svg path.tem');
            if (p) { soltar(); setUF(p.dataset.uf === uf ? '' : p.dataset.uf); return; }
            if (fixo && !t.closest('.mpa-tip')) soltar();
        });
        ouvir(document, 'keydown', e => {
            if (e.key !== 'Escape' || closeMenus()) return;
            if (fixo) soltar();
            else if (uf) setUF('');
        });

        preparar();
    }

    // ─────────────────────────────────────────────────────────
    //  ADMINISTRAÇÃO → CLIENTES: o campo das DANFEs fica verde com
    //  arquivo escolhido e volta vazio depois de importar.
    // ─────────────────────────────────────────────────────────
    // O campo das DANFEs importa assim que elas são escolhidas (sem outro
    // botão); verde enquanto lê, vazio de novo no fim.
    function initClientes() {
        const form = $('#cliImportar');
        const inp = form && $('#cliArquivos', form);
        if (inp) {
            const campo = inp.closest('.cli-campo');
            const marcar = () => campo.classList.toggle('tem-arquivo', !!(inp.files && inp.files.length));
            inp.addEventListener('click', e => { if (form.classList.contains('htmx-request')) e.preventDefault(); });
            inp.addEventListener('change', () => {
                marcar();
                if (inp.files && inp.files.length) window.htmx.trigger(form, 'submit');
            });
            form.addEventListener('htmx:afterRequest', () => { inp.value = ''; marcar(); });
        }
        const caixa = $('#cliTabela');
        if (caixa) initClientesTabela(caixa);
    }

    // A tabela de clientes: o filtro em cada coluna (como em Dados
    // completos). A tabela é trocada inteira depois de gravar ou importar:
    // os filtros ficam aqui e voltam na tabela nova.
    function initClientesTabela(caixa) {
        const filtros = new Map(); // coluna (data-key) → Set dos valores aceitos
        const CHAVE = 'aslam-clientes-filtros';
        const MAX_ITENS = 1500;
        const coll = new Intl.Collator('pt-BR', { numeric: true, sensitivity: 'base' });
        const semAcento = t => t.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();
        let painel = null;

        const ths = () => $$('.cli-tabela thead th[data-key]', caixa);
        const linhas = () => $$('.cli-tabela tbody tr[data-cnpj]', caixa);

        caixa.addEventListener('click', e => {
            const fb = e.target.closest('[data-filtro]');
            if (fb) { abrirFiltro(fb.closest('th')); return; }
            if (e.target.closest('[data-cli="limpar-filtros"]')) { filtros.clear(); fecharFiltro(); aplicarFiltros(); }
        });
        caixa.addEventListener('htmx:afterSwap', e => {
            if (e.detail.target !== caixa) return;
            fecharFiltro();
            aplicarFiltros();
        });

        // ── Filtro por coluna, como em Dados completos ──
        // Só esconde linhas na tela; os filtros ficam na aba do navegador.
        function indices() {
            const m = new Map();
            ths().forEach((th, i) => m.set(th.dataset.key, i));
            return m;
        }
        const valorCelula = (tr, i) => (tr.cells[i] ? tr.cells[i].dataset.v || '' : '').trim();
        function passa(tr, idx, ignorar) {
            for (const [key, aceitos] of filtros) {
                if (key !== ignorar && idx.has(key) && !aceitos.has(valorCelula(tr, idx.get(key)))) return false;
            }
            return true;
        }
        function aplicarFiltros() {
            const idx = indices(), todas = linhas();
            let visiveis = 0;
            todas.forEach(tr => {
                const ok = passa(tr, idx, null);
                tr.classList.toggle('filtrada', !ok);
                if (ok) visiveis++;
            });
            ths().forEach(th => th.classList.toggle('filtrado', filtros.has(th.dataset.key)));
            const cont = $('[data-cli-contagem]', caixa);
            if (cont) cont.textContent = (filtros.size ? visiveis + ' de ' : '') + todas.length + ' CNPJ(s)';
            const lim = $('[data-cli="limpar-filtros"]', caixa);
            if (lim) lim.hidden = !filtros.size;
            try {
                if (filtros.size) {
                    const salvo = {};
                    filtros.forEach((aceitos, k) => { salvo[k] = Array.from(aceitos); });
                    sessionStorage.setItem(CHAVE, JSON.stringify(salvo));
                } else sessionStorage.removeItem(CHAVE);
            } catch (err) { /* sem sessionStorage: o filtro só não volta depois de recarregar */ }
        }
        // Ordem na lista: números pelo valor, o resto em ordem alfabética;
        // as vazias por último.
        function ordenar(valores, tipo) {
            const num = v => {
                if (tipo !== 'num') return null;
                const n = parseFloat(v.replace(/\./g, '').replace(',', '.'));
                return isNaN(n) ? null : n;
            };
            return valores.sort((a, b) => {
                if (a === '' || b === '') return a === '' ? (b === '' ? 0 : 1) : -1;
                const ka = num(a), kb = num(b);
                if (ka !== null && kb !== null) return ka - kb;
                return coll.compare(a, b);
            });
        }
        function fecharFiltro() {
            if (!painel) return;
            painel.el.remove();
            if (painel.btn.isConnected) painel.btn.setAttribute('aria-expanded', 'false');
            painel = null;
        }
        function abrirFiltro(th) {
            const key = th.dataset.key;
            if (painel && painel.key === key) { fecharFiltro(); return; }
            fecharFiltro();
            const btn = $('[data-filtro]', th);
            const nome = th.lastChild ? th.lastChild.textContent.trim() : key;
            // A lista traz os valores das linhas que passam nos OUTROS filtros.
            const idx = indices(), i = idx.get(key), qtd = new Map();
            linhas().forEach(tr => {
                if (!passa(tr, idx, key)) return;
                const v = valorCelula(tr, i);
                qtd.set(v, (qtd.get(v) || 0) + 1);
            });
            const valores = ordenar(Array.from(qtd.keys()), th.dataset.tipo);
            const atuais = filtros.get(key);
            const marcado = new Map(valores.map(v => [v, atuais ? atuais.has(v) : true]));

            const el = document.createElement('div');
            el.className = 'dados-filtro-painel';
            el.setAttribute('role', 'dialog');
            el.setAttribute('aria-label', 'Filtrar ' + nome);
            el.innerHTML = '<div class="dfp-tit"></div>' +
                '<input type="search" class="edit-input dfp-busca" placeholder="Pesquisar" aria-label="Pesquisar valores">' +
                '<label class="dfp-item dfp-todos"><input type="checkbox"><span>(Selecionar tudo)</span></label>' +
                '<div class="dfp-lista"></div><div class="dfp-nota"></div>' +
                '<div class="dfp-acoes"><button type="button" class="btn btn-sm" data-f="limpar">Limpar</button><span class="dfp-esp"></span>' +
                '<button type="button" class="btn btn-sm" data-f="cancelar">Cancelar</button>' +
                '<button type="button" class="btn btn-sm btn-accent" data-f="aplicar">Aplicar</button></div>';
            $('.dfp-tit', el).textContent = nome;
            const busca = $('.dfp-busca', el), lista = $('.dfp-lista', el), nota = $('.dfp-nota', el);
            const todos = $('.dfp-todos input', el), btnAplicar = $('[data-f="aplicar"]', el);

            const naBusca = () => {
                const q = semAcento(busca.value.trim());
                return q ? valores.filter(v => semAcento(v === '' ? '(vazias)' : v).indexOf(q) >= 0) : valores;
            };
            function marcarTodos() {
                const vs = naBusca();
                const n = vs.filter(v => marcado.get(v)).length;
                todos.checked = vs.length > 0 && n === vs.length;
                todos.indeterminate = n > 0 && n < vs.length;
                btnAplicar.disabled = n === 0;
            }
            function desenhar() {
                const vs = naBusca();
                const frag = document.createDocumentFragment();
                vs.slice(0, MAX_ITENS).forEach(v => {
                    const lb = document.createElement('label');
                    lb.className = 'dfp-item';
                    const cb = document.createElement('input');
                    cb.type = 'checkbox';
                    cb.checked = marcado.get(v);
                    cb.addEventListener('change', () => { marcado.set(v, cb.checked); marcarTodos(); });
                    const tx = document.createElement('span');
                    tx.textContent = v === '' ? '(Vazias)' : v;
                    tx.title = tx.textContent;
                    if (v === '') tx.className = 'dfp-vazio';
                    const n = document.createElement('em');
                    n.textContent = qtd.get(v);
                    lb.append(cb, tx, n);
                    frag.appendChild(lb);
                });
                lista.textContent = '';
                lista.appendChild(frag);
                nota.textContent = vs.length > MAX_ITENS ? 'Mostrando ' + MAX_ITENS + ' de ' + vs.length + ' valores: pesquise para refinar.' :
                    (vs.length ? '' : 'Nenhum valor encontrado.');
                marcarTodos();
            }
            function aplicar() {
                const q = busca.value.trim();
                // Com busca, valem só os itens encontrados e marcados (como no Excel).
                const aceitos = new Set((q ? naBusca() : valores).filter(v => marcado.get(v)));
                if (!aceitos.size) return;
                if (!q && aceitos.size === valores.length) filtros.delete(key);
                else filtros.set(key, aceitos);
                fecharFiltro();
                aplicarFiltros();
            }
            todos.addEventListener('change', () => { naBusca().forEach(v => marcado.set(v, todos.checked)); desenhar(); });
            busca.addEventListener('input', debounce(desenhar, 120));
            el.addEventListener('click', e => {
                const b = e.target.closest('[data-f]');
                if (!b) return;
                if (b.dataset.f === 'aplicar') aplicar();
                else if (b.dataset.f === 'cancelar') { fecharFiltro(); btn.focus(); }
                else if (b.dataset.f === 'limpar') { filtros.delete(key); fecharFiltro(); aplicarFiltros(); btn.focus(); }
            });
            el.addEventListener('keydown', e => {
                if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); fecharFiltro(); btn.focus(); }
                else if (e.key === 'Enter' && e.target === busca) { e.preventDefault(); aplicar(); }
            });

            painel = { el, btn, key };
            btn.setAttribute('aria-expanded', 'true');
            document.body.appendChild(el);
            desenhar();
            posicionarFiltro();
            busca.focus();
        }
        // O painel acompanha o funil quando a tela rola.
        function posicionarFiltro() {
            if (!painel) return;
            if (!painel.btn.isConnected) { fecharFiltro(); return; }
            const r = painel.btn.getBoundingClientRect(), el = painel.el, w = el.offsetWidth, h = el.offsetHeight;
            el.style.left = Math.max(8, Math.min(r.right - w, window.innerWidth - w - 8)) + 'px';
            el.style.top = Math.max(8, Math.min(r.bottom + 4, window.innerHeight - h - 8)) + 'px';
        }
        document.addEventListener('mousedown', e => {
            if (painel && !painel.el.contains(e.target) && !e.target.closest('[data-filtro]')) fecharFiltro();
        });
        document.addEventListener('scroll', posicionarFiltro, { passive: true, capture: true });
        window.addEventListener('resize', posicionarFiltro);

        try {
            const salvo = JSON.parse(sessionStorage.getItem(CHAVE) || 'null');
            if (salvo && typeof salvo === 'object') Object.keys(salvo).forEach(k => {
                if (Array.isArray(salvo[k])) filtros.set(k, new Set(salvo[k].map(String)));
            });
        } catch (err) { /* sessionStorage indisponível ou corrompido: começa sem filtro */ }
        if (filtros.size) aplicarFiltros();
    }

    // ─────────────────────────────────────────────────────────
    // ─────────────────────────────────────────────────────────
    //  CELULAR: ao rolar a grade (.rola-dados), a tela (.rola-topo) sobe o
    //  cabeçalho e os cards e a grade fica com a tela inteira. A volta é a
    //  rolagem do navegador: no topo da grade, puxar para baixo os traz.
    // ─────────────────────────────────────────────────────────
    document.addEventListener('scroll', e => {
        const el = e.target;
        if (!telaDeCelular.matches || !(el instanceof Element) || el.scrollTop < 8) return;
        const dados = el.closest('.rola-dados');
        const topo = dados && dados.closest('.rola-topo');
        if (!topo || topo._subindo) return;
        const alvo = Math.min(dados.offsetTop - 10, topo.scrollHeight - topo.clientHeight);
        if (topo.scrollTop >= alvo - 1) return;
        topo._subindo = true;
        topo.scrollTo({ top: alvo, behavior: 'smooth' });
        setTimeout(() => { topo._subindo = false; }, 450);
    }, true);

    document.addEventListener('DOMContentLoaded', () => {
        if (page === 'painel') initPainel();
        if (page === 'relatorios') initDashboard();
        if (page === 'admin_dados' || page === 'admin_fiscais') initDados();
        if (page === 'admin_clientes') initClientes();
        if (page === 'mapa') initMapa($('.mpa'));
        if (page.indexOf('admin_') === 0 || page === 'senha') {
            document.addEventListener('keydown', e => { if (e.key === 'Escape') closeMenus(); });
            // Celular: a faixa das seções rola de lado; a seção aberta fica à vista.
            const nav = $('.adm-nav'), aberta = nav && nav.querySelector('.btn-accent');
            if (aberta && nav.scrollWidth > nav.clientWidth) nav.scrollLeft = aberta.offsetLeft - (nav.clientWidth - aberta.offsetWidth) / 2;
        }
        // Toda tela logada abre o tempo real (é também a presença em Acessos);
        // o WMS abre o dele (/wms/eventos), que já conta a presença.
        if (page && page !== 'wms') { startLive(); initNotifRastreio(); }
    });
})();
