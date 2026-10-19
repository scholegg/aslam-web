// ─────────────────────────────────────────────────────────────
//  ASLAM WEB — comportamento do navegador
//
//  O servidor renderiza tudo (htmx). Aqui fica só o que é da tela:
//  pilha de modais, atalhos, tooltip, paginação adaptativa, estado
//  dos painéis de atraso/alerta (que nunca vai ao banco), calculadora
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
    const csrfMeta = $('meta[name="csrf-token"]');
    const CSRF = csrfMeta ? csrfMeta.content : '';

    document.addEventListener('htmx:configRequest', e => {
        e.detail.headers['X-Client-Id'] = CLIENT_ID;
        if (CSRF) e.detail.headers['X-CSRF-Token'] = CSRF;
    });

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
        if (r.notasAmbiguas && r.notasAmbiguas.length) console.warn('DANFE — NFs não gravadas (mais de uma viagem possível):', r.notasAmbiguas);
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

    // "2026-06-22T14:30" -> "22/06/2026 14:30:00"
    function fmtIsoFull(iso) {
        const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?/.exec(iso || '');
        if (!m) return iso || '';
        return `${m[3]}/${m[2]}/${m[1]} ${m[4]}:${m[5]}:${m[6] || '00'}`;
    }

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
        if (ov.dataset.kind === 'late') lateCommit(ov);
        if (!o.silent && ov.dataset.cancelToken) {
            ajax('POST', '/importar/csv/cancelar', { values: { token: ov.dataset.cancelToken }, swap: 'none' });
        }
        ov.remove();
        const prev = focusStack.pop();
        if (prev && document.contains(prev) && typeof prev.focus === 'function') prev.focus();
    }

    function initOverlay(ov) {
        if (!ov || ov.dataset.ready) return;
        ov.dataset.ready = '1';
        // Painel do mesmo tipo já aberto (clique duplo): fica só o novo.
        const name = ov.dataset.modal;
        $$(`#modais > .overlay[data-modal="${name}"]`).forEach(o => { if (o !== ov) o.remove(); });

        const focus = $('[autofocus]', ov) || $('input:not([type=hidden]), textarea, select, button', ov);
        if (focus) {
            setTimeout(() => {
                focus.focus();
                if (focus.matches('[data-select]') && focus.select) focus.select();
            }, 0);
        }
        if (ov.matches('[data-calc]') || $('[data-calc]', ov)) calcRefresh($('[data-calc]', ov) || ov);
        if (ov.dataset.kind === 'late') lateOpen(ov);
        if (ov.dataset.kind === 'alert') alertOpen(ov);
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

    // Formulários com confirmação (admin).
    document.addEventListener('submit', e => {
        const f = e.target.closest && e.target.closest('form[data-confirm]');
        if (f && !window.confirm(f.dataset.confirm)) e.preventDefault();
    }, true);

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
        const calcOv = overlayByName('calcOverlay');
        const calcForm = calcOv && $('form[data-calc-obs]', calcOv);
        closeOverlay(obsForm.closest('.overlay'), { silent: true });
        if (calcForm) window.htmx.trigger(calcForm, 'calc-confirmado');
    }

    // O texto digitado na caixa acompanha o cálculo (sobrevive a um Cancelar).
    document.addEventListener('input', e => {
        if (!e.target.matches || !e.target.matches('form[data-obs-form] input[name=obs]')) return;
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
    //  PAINEL DE ATRASOS (Ctrl+Alt+A) — previsões só na tela
    // ─────────────────────────────────────────────────────────
    const late = { forecasts: new Map(), dismissed: new Set(), edit: false };

    function lateCommit(ov) {
        $$('.late-fc input', ov).forEach(inp => {
            const key = inp.closest('tr').dataset.key;
            if (key) late.forecasts.set(key, inp.value || '');
        });
    }

    function lateRender(ov) {
        const rows = $$('tbody tr[data-key]', ov);
        let n = 0;
        rows.forEach(tr => {
            const key = tr.dataset.key;
            const hide = late.dismissed.has(key);
            tr.hidden = hide;
            if (hide) return;
            n++;
            const td = $('.late-fc', tr);
            const stored = late.forecasts.has(key) ? late.forecasts.get(key) : td.dataset.default;
            td.textContent = '';
            if (late.edit) {
                const inp = document.createElement('input');
                inp.type = 'datetime-local';
                inp.className = 'edit-input late-forecast-input';
                inp.value = stored || '';
                td.appendChild(inp);
            } else {
                const span = document.createElement('span');
                span.className = 'late-forecast-view';
                span.textContent = late.forecasts.has(key) ? (stored ? fmtIsoFull(stored) : '—') : (td.dataset.defaultText || '—');
                td.appendChild(span);
            }
        });
        const table = $('table', ov);
        if (table) table.hidden = n === 0;
        const empty = $('[data-empty]', ov);
        if (empty) empty.hidden = n > 0;
        const sub = $('.panel-sub', ov);
        if (sub) {
            sub.textContent = `${n} viagem(ns) ATRASADA / POSSÍVEL ATRASO · Competência ${ov.dataset.label}` +
                (late.edit ? ' · EDITANDO (Ctrl+E conclui)' : ' · Ctrl+E edita previsões');
        }
    }

    function lateOpen(ov) {
        late.edit = false;
        late.dismissed.clear();
        lateRender(ov);
    }

    function lateToggleEdit() {
        const ov = overlayByName('lateOverlay');
        if (!ov) return;
        if (late.edit) lateCommit(ov); // 2º Ctrl+E guarda e volta à leitura
        late.edit = !late.edit;
        lateRender(ov);
    }

    // ── Alertas: lista de documentos; o subtítulo conta AEs pelo índice oficial ──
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
        const key = btn.closest('tr').dataset.key;
        if (ov.dataset.kind === 'late') {
            if (late.edit) lateCommit(ov); // preserva o que já foi digitado nas outras linhas
            late.dismissed.add(key);
            lateRender(ov);
        } else {
            alertState.dismissed.add(key);
            alertRender(ov);
        }
    });

    // Recarga das listas abertas após uma alteração (mantém o que foi dispensado).
    function refreshListPanels() {
        ['lateOverlay', 'alertOverlay'].forEach(name => {
            const ov = overlayByName(name);
            if (!ov || !ov.dataset.refresh) return;
            if (name === 'lateOverlay' && late.edit) lateCommit(ov);
            fetch(ov.dataset.refresh, { headers: { 'HX-Request': 'true', 'X-Client-Id': CLIENT_ID }, credentials: 'same-origin' })
                .then(r => (r.ok ? r.text() : null))
                .then(html => {
                    if (html == null || !ov.isConnected) return;
                    $('[data-body]', ov).innerHTML = html;
                    if (name === 'lateOverlay') lateRender(ov); else alertRender(ov);
                })
                .catch(() => { });
        });
    }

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
            } else if (!p.contains(e.target)) {
                p.hidden = true;
            }
        });
    });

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
        const es = new EventSource('/eventos');
        es.addEventListener('open', () => { if (status) { status.textContent = '● ao vivo'; status.style.color = ''; } });
        es.addEventListener('error', () => { if (status) { status.textContent = '○ reconectando…'; status.style.color = '#F59E0B'; } });
        es.addEventListener('mudanca', ev => {
            let data;
            try { data = JSON.parse(ev.data); } catch (err) { return; }
            if (data.origin && data.origin === CLIENT_ID) return; // a própria aba já se atualizou
            liveHandlers.forEach(fn => { try { fn(data); } catch (err) { console.error(err); } });
        });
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
        document.addEventListener('htmx:afterSwap', e => {
            if (!e.detail.target || e.detail.target.id !== 'tabela') return;
            const t = $('#tabela');
            if (t) {
                field('p').value = t.dataset.page; // o servidor ajusta página fora do intervalo
                renderPager(Number(t.dataset.pages), Number(t.dataset.page));
                const exp = $('#btnExport');
                if (exp) exp.href = '/exportar?c=' + encodeURIComponent(t.dataset.comp);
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
            if (e.target.closest('#btnNewRecord')) { startImport('csv'); return; }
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

        document.addEventListener('painel-ir', e => api.reload({ c: e.detail.c, p: 1 }));
        document.addEventListener('viagens-changed', () => { api.reload(); refreshListPanels(); });

        // ── Importações (uma por vez; o 2º clique não abre outro diálogo) ──
        let importing = false;
        function startImport(kind) {
            if (importing) return;
            const f = kind === 'csv' ? $('#formCsv') : $('#formDanfe');
            const input = $('input[type=file]', f);
            input.value = '';
            input.click();
        }
        [['#formCsv', 'Importação cancelada.'], ['#formDanfe', 'Importação de DANFE cancelada.']].forEach(([sel, msg]) => {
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
        const tip = $('#docTip');
        let tipAnchor = null;
        function showTip(btn) {
            if (!tip || tipAnchor === btn) return;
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
            if (!tip) return;
            tip.classList.remove('show');
            tip.setAttribute('aria-hidden', 'true');
        }
        document.addEventListener('mouseover', e => {
            const b = e.target.closest && e.target.closest('#tbody [data-tip]');
            if (b) showTip(b);
        });
        document.addEventListener('mouseout', e => {
            const b = e.target.closest && e.target.closest('#tbody [data-tip]');
            if (b && !(e.relatedTarget && b.contains(e.relatedTarget))) hideTip();
        });
        document.addEventListener('focusin', e => {
            const b = e.target.closest && e.target.closest('#tbody [data-tip]');
            if (b) showTip(b); else hideTip();
        });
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
            if (Number.isFinite(p)) api.reload({ p: p });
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
            // Ctrl+E antes da trava de digitação: em edição, o foco está nos campos.
            if (e.ctrlKey && !e.altKey && !e.shiftKey && key === 'e' && overlayByName('lateOverlay')) {
                e.preventDefault();
                lateToggleEdit();
                return;
            }
            // Ctrl+Alt+A: e.code independe do layout/AltGr.
            if (e.ctrlKey && e.altKey && (e.code === 'KeyA' || key === 'a')) {
                e.preventDefault();
                ajax('GET', '/painel/atrasos?c=' + encodeURIComponent(api.comp()), { target: '#modais', swap: 'beforeend' });
                return;
            }
            if (isTypingTarget(e.target)) return;

            // Ctrl+N é reservado pelo navegador (nova janela); Ctrl+Alt+N funciona sempre.
            if (e.ctrlKey && (e.code === 'KeyN' || key === 'n')) {
                e.preventDefault();
                startImport('csv');
                return;
            }
            if (e.ctrlKey && e.altKey && (e.code === 'KeyG' || key === 'g')) {
                e.preventDefault();
                const datas = overlayByName('docDateOverlay');
                const id = selectedId || (datas && datas.dataset.trip);
                if (!id) { showToast('Selecione um documento primeiro para informar a descarga.', 'danger'); return; }
                ajax('GET', '/viagens/' + encodeURIComponent(id) + '/descarga', { target: '#modais', swap: 'beforeend' });
            }
        });

        // ── Tempo real ──
        const liveReload = debounce(() => { api.reload(); refreshListPanels(); }, 400);
        onLive(data => {
            if (data.kind === 'usuarios') return;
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
        onLive(data => { if (data.kind !== 'usuarios') liveReload(); });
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
        const cols = $$('thead th[data-key]', tabela).map(th => ({
            key: th.dataset.key,
            calc: th.hasAttribute('data-calc'),
            dica: th.dataset.dica || '',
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
        const urlMes = extra => '/admin/dados?c=' + encodeURIComponent(comp) + (editando ? '&editar=1' : '') + (extra || '');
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
            if (!editando || !td || td.classList.contains('calc') || td.classList.contains('rn')) return;
            const tr = td.parentElement;
            if (!(tr.dataset.id || tr.dataset.tmp) || tr.classList.contains('excluida')) return;
            fechar(true);
            celula = td;
            const col = cols[td.cellIndex - 1];
            editor.value = valor(td);
            editor.placeholder = col ? col.dica : '';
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
                while (i > 0 && i < tr.cells.length && tr.cells[i].classList.contains('calc')) i += dCol;
                if (i > 0 && i < tr.cells.length) alvo = tr.cells[i];
            } else {
                const prox = r => (dLinha > 0 ? r.nextElementSibling : r.previousElementSibling);
                let r = prox(tr);
                while (r && (r.classList.contains('excluida') || !(r.dataset.id || r.dataset.tmp))) r = prox(r);
                if (r) alvo = r.cells[td.cellIndex];
            }
            if (alvo) {
                alvo.scrollIntoView({ block: 'nearest', inline: 'nearest' });
                abrir(alvo);
            }
        }
        editor.addEventListener('keydown', e => {
            if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); fechar(false); return; }
            if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); const td = celula; fechar(true); mover(td, 1, 0); return; }
            if (e.key === 'Tab') { e.preventDefault(); const td = celula; fechar(true); mover(td, 0, e.shiftKey ? -1 : 1); }
        });
        editor.addEventListener('input', ajustarAltura);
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
            const vals = celulas(tr).map((td, i) => (cols[i].calc ? '' : valor(td)));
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

        function setEditando(on) {
            if (!on && pendentes() > 0) {
                if (!window.confirm('Há alterações não gravadas. Sair da edição e descartá-las?')) return;
                saindo = true;
                location.replace('/admin/dados?c=' + encodeURIComponent(comp));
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
                        if (!cols[i].calc && v.trim() !== '') valores[cols[i].key] = v;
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
                const r = await fetch('/admin/dados/gravar', {
                    method: 'POST', credentials: 'same-origin',
                    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': CSRF, 'X-Client-Id': CLIENT_ID },
                    body: JSON.stringify({ comp, edicoes, novas, exclusoes }),
                });
                resp = await r.json().catch(() => null);
            } catch (err) { resp = null; }
            gravando = false;
            $('span', btnGravar).textContent = 'Gravar alterações';
            if (resp && resp.ok) {
                saindo = true;
                location.replace(urlMes('&ok=' + encodeURIComponent(resp.msg)));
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
                abrir($('td:not(.rn):not(.calc)', tr));
            } else if (acao === 'descartar') {
                if (!pendentes() || window.confirm('Descartar todas as alterações pendentes?')) { saindo = true; location.replace(urlMes()); }
            } else if (acao === 'gravar') gravar();
            else if (acao === 'recarregar') { saindo = true; location.replace(urlMes()); }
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

        if (box.hasAttribute('data-editar')) setEditando(true);
        atualizar();
    }

    // ═════════════════════════════════════════════════════════
    //  MAPA DE VIAGENS
    //  O servidor desenha tudo; aqui ficam a métrica escolhida nos
    //  indicadores, o estado selecionado (com zoom), as dicas, o
    //  contador das diárias e a recarga ao vivo.
    // ═════════════════════════════════════════════════════════
    function initMapa() {
        const raiz = $('.mpa');
        const tip = $('#mpaTip');
        if (!raiz || !tip) return;
        const brl = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL' });
        const temUF = (lista, uf) => (' ' + (lista || '') + ' ').indexOf(' ' + uf + ' ') >= 0;
        let metrica = '';
        let uf = '';
        let atual = null;   // elemento sob o mouse
        let fixo = null;    // dica presa por clique/toque
        let escopoBrasil = '';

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
            if (top + r.height > innerHeight - m) top = Math.max(m, innerHeight - r.height - m);
            tip.style.left = left + 'px';
            tip.style.top = top + 'px';
        }
        function mostrar(el, x, y) {
            const c = conteudo(el);
            if (!c) return;
            tip.replaceChildren(c);
            tip.hidden = false;
            contarDiarias();
            if (x == null) {
                const r = el.getBoundingClientRect();
                x = r.left + r.width / 2;
                y = r.top + r.height / 2;
            }
            posicionar(x, y);
        }
        function esconder() { tip.hidden = true; tip.replaceChildren(); }
        function focar(v, on) {
            $$('.mpa-truck[data-v="' + v + '"], .mpa-lista tr[data-v="' + v + '"]', raiz).forEach(el => el.classList.toggle('foco', on));
        }
        const alvo = t => (t && t.closest) ? t.closest('.mpa-truck, .mpa-svg path.tem, .mpa-lista tr[data-v]') : null;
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
            esconder();
        }

        // ── Métrica (indicadores) e estado selecionado ──
        function setMetrica(m) {
            metrica = m || '';
            const palco = $('.mpa-palco', raiz);
            if (palco) palco.dataset.metrica = metrica;
            $$('.mpa-kpi', raiz).forEach(b => {
                const on = b.dataset.metrica === metrica;
                b.classList.toggle('on', on);
                b.setAttribute('aria-pressed', on ? 'true' : 'false');
            });
            $$('.mpa-truck', raiz).forEach(t => t.classList.toggle('apagado', !!metrica && t.dataset.st !== metrica));
            $$('.mpa-uf', raiz).forEach(l => {
                const q = l.getAttribute(metrica ? 'data-q-' + metrica : 'data-q') || '0';
                $('b', l).textContent = q;
                l.style.opacity = q === '0' ? '0' : '';
            });
        }
        function setUF(u) {
            const palco = $('.mpa-palco', raiz);
            if (!palco) return;
            uf = u && document.getElementById('mpa-uf-' + u) ? u : '';
            palco.classList.toggle('com-uf', !!uf);
            $$('.mpa-svg path', raiz).forEach(p => p.classList.toggle('sel', p.dataset.uf === uf));
            $$('.mpa-uf', raiz).forEach(l => l.classList.toggle('sel', l.dataset.uf === uf));
            $$('.mpa-truck', raiz).forEach(t => t.classList.toggle('fora', !!uf && !temUF(t.dataset.ufs, uf)));
            $$('.mpa-lista', raiz).forEach(l => {
                let n = 0;
                $$('tr[data-v]', l).forEach(tr => {
                    const dentro = !uf || temUF(tr.dataset.ufs, uf);
                    tr.classList.toggle('fora', !dentro);
                    if (dentro) n++;
                });
                const c = $('[data-mpa-conta]', l);
                if (c) c.textContent = n;
                const tb = $('table', l);
                if (tb) tb.hidden = n === 0;
                const vz = $('.mpa-lista-vazia', l);
                if (vz) vz.hidden = n > 0;
            });
            const esc = $('[data-mpa-escopo]', raiz);
            if (esc) {
                if (uf) esc.replaceChildren(document.getElementById('mpa-uf-' + uf).content.cloneNode(true));
                else esc.innerHTML = escopoBrasil;
            }
            const bt = $('[data-mpa-brasil]', raiz);
            if (bt) bt.hidden = !uf;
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

        // ── Recarga (troca de mês/semana, ao vivo e a cada 2 minutos) ──
        function preparar() {
            atual = null;
            fixo = null;
            esconder();
            const esc = $('[data-mpa-escopo]', raiz);
            escopoBrasil = esc ? esc.innerHTML : '';
            setMetrica(metrica);
            setUF(uf);
            contarDiarias();
        }
        function recarregar() {
            const c = $('#mapa');
            if (!c || document.hidden) return;
            let url = '/mapa?c=' + encodeURIComponent(c.dataset.comp);
            if (c.dataset.sem && c.dataset.sem !== '0') url += '&sem=' + encodeURIComponent(c.dataset.sem);
            raiz.classList.add('carregando');
            const fim = () => raiz.classList.remove('carregando');
            window.htmx.ajax('GET', url, { target: '#mapa', swap: 'outerHTML' }).then(fim, fim);
        }
        document.addEventListener('htmx:afterSettle', () => { if ($('#mapa')) preparar(); });
        onLive(data => {
            const c = $('#mapa');
            if (!c || (data && data.comps && data.comps.length && data.comps.indexOf(c.dataset.comp) < 0)) return;
            recarregarLogo();
        });
        const recarregarLogo = debounce(recarregar, 700);
        setInterval(recarregar, 120000);
        setInterval(contarDiarias, 1000);
        document.addEventListener('visibilitychange', () => { if (!document.hidden) recarregar(); });
        window.addEventListener('resize', debounce(zoom, 150));

        // ── Eventos ──
        raiz.addEventListener('mouseover', e => entrar(alvo(e.target), e.clientX, e.clientY));
        raiz.addEventListener('mousemove', e => { if (atual && !fixo && !tip.hidden) posicionar(e.clientX, e.clientY); });
        raiz.addEventListener('mouseleave', sair);
        raiz.addEventListener('focusin', e => { const a = alvo(e.target); if (a) entrar(a); });
        raiz.addEventListener('focusout', () => sair());
        raiz.addEventListener('scroll', () => { if (!fixo) sair(); }, true);
        raiz.addEventListener('click', e => {
            const t = e.target;
            const kpi = t.closest('.mpa-kpi');
            if (kpi) { setMetrica(kpi.dataset.metrica === metrica ? '' : kpi.dataset.metrica); return; }
            if (t.closest('[data-mpa-recarregar]')) { recarregar(); return; }
            if (t.closest('[data-mpa-brasil]')) { soltar(); setUF(''); return; }
            const cam = t.closest('.mpa-truck');
            if (cam) {
                // Clique/toque prende a dica (no celular não há "passar o mouse").
                const era = fixo === cam;
                soltar();
                if (!era) { fixo = cam; cam.classList.add('foco'); mostrar(cam); }
                return;
            }
            const tr = t.closest('.mpa-lista tr[data-v]');
            if (tr) {
                const c = $('.mpa-truck[data-v="' + tr.dataset.v + '"]', raiz);
                if (c && c.dataset.cam) setUF(c.dataset.cam);
                return;
            }
            const p = t.closest('.mpa-svg path.tem');
            if (p) { soltar(); setUF(p.dataset.uf === uf ? '' : p.dataset.uf); return; }
            if (fixo && !t.closest('.mpa-tip')) soltar();
        });
        raiz.addEventListener('keydown', e => {
            const tr = e.target.closest && e.target.closest('.mpa-lista tr[data-v]');
            if (tr && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); tr.click(); }
        });
        document.addEventListener('keydown', e => {
            if (e.key !== 'Escape' || closeMenus()) return;
            if (fixo) soltar();
            else if (uf) setUF('');
        });

        preparar();
    }

    // ─────────────────────────────────────────────────────────
    document.addEventListener('DOMContentLoaded', () => {
        if (page === 'painel') initPainel();
        if (page === 'relatorios') initDashboard();
        if (page === 'admin_dados') initDados();
        if (page === 'mapa') initMapa();
        if (page.indexOf('admin_') === 0 || page === 'senha') {
            document.addEventListener('keydown', e => { if (e.key === 'Escape') closeMenus(); });
        }
        if (page === 'painel' || page === 'relatorios' || page === 'admin_dados' || page === 'mapa') startLive();
    });
})();
