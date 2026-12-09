/* Orçamento de Logística MI (/orcamento): troca de revisão, janelas da
   revisão (nova, editar), confirmações, importação, o Resumo (recolher as
   unidades) e a edição das grades de premissas: as células alteradas ficam
   marcadas até "Gravar alterações", que envia todas de uma vez (todas ou
   nenhuma). Colar do Excel (Ctrl+V) preenche a partir da célula. */
(function () {
    'use strict';
    const $ = (sel, root) => (root || document).querySelector(sel);
    const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
    const raiz = $('#orc');
    if (!raiz) return;
    const csrfMeta = $('meta[name="csrf-token"]');
    const CSRF = csrfMeta ? csrfMeta.content : '';
    const toast = (msg, tipo) => { if (window.showToast) window.showToast(msg, tipo); };
    const rev = raiz.dataset.rev;

    // ── Revisão: troca, janelas, confirmações, importação ──
    const sel = $('#orcRevisao');
    if (sel) sel.addEventListener('change', () => {
        if (pendentes().length && !window.confirm('Há alterações não gravadas. Trocar de revisão e descartá-las?')) { sel.value = rev; return; }
        saindo = true;
        const aba = new URLSearchParams(location.search).get('aba');
        location.href = '/orcamento/' + encodeURIComponent(sel.value) + (aba ? '?aba=' + encodeURIComponent(aba) : '');
    });

    function abrirJanela(id) {
        const tpl = document.getElementById(id);
        const modais = $('#modais');
        if (!tpl || !modais) return;
        const ov = tpl.content.firstElementChild.cloneNode(true);
        modais.appendChild(ov);
        const foco = $('[autofocus]', ov) || $('input:not([type=hidden]), select, textarea', ov);
        if (foco) setTimeout(() => foco.focus(), 0);
        const origem = $('[data-orc-origem]', ov);
        const anterior = $('[data-orc-anterior]', ov);
        if (origem && anterior) {
            const ver = () => { anterior.hidden = origem.value === '0'; };
            origem.addEventListener('change', ver);
            ver();
        }
    }
    function fecharMenus() {
        $$('[data-menu-panel]').filter(p => !p.hidden).forEach(p => {
            p.hidden = true;
            const t = p.parentElement && $('[data-menu-toggle]', p.parentElement);
            if (t) t.setAttribute('aria-expanded', 'false');
        });
    }
    document.addEventListener('click', e => {
        const b = e.target.closest('[data-orc-modal]');
        if (b) { e.preventDefault(); fecharMenus(); abrirJanela(b.dataset.orcModal); return; }
        if (e.target.closest('[data-orc-importar]')) {
            fecharMenus();
            const f = $('#orcImportar input[type=file]');
            if (f) { f.value = ''; f.click(); }
        }
    });
    const imp = $('#orcImportar');
    if (imp) $('input[type=file]', imp).addEventListener('change', e => {
        const arq = e.target.files && e.target.files[0];
        if (!arq) return;
        if (!window.confirm('Importar "' + arq.name + '" para esta revisão?\nAs células das abas presentes na planilha substituem as do sistema (célula vazia apaga o valor). Se alguma célula tiver problema, nada é importado.')) return;
        saindo = true;
        imp.submit();
    });
    // Esc fecha o menu aberto; sem menu, a janela de cima (memória, nova
    // revisão). O app.js só faz isso no painel.
    let focoAntes = null;
    document.addEventListener('focusin', e => { if (!e.target.closest('#modais')) focoAntes = e.target; });
    document.addEventListener('keydown', e => {
        if (e.key !== 'Escape' || e.defaultPrevented) return;
        if ($$('[data-menu-panel]').some(p => !p.hidden)) { e.preventDefault(); fecharMenus(); return; }
        const ovs = $$('#modais > .overlay');
        if (!ovs.length) return;
        e.preventDefault();
        ovs[ovs.length - 1].remove();
        if (focoAntes && document.contains(focoAntes)) focoAntes.focus();
    });
    document.addEventListener('submit', e => {
        const f = e.target.closest('form[data-orc-confirma]');
        if (f && !window.confirm(f.dataset.orcConfirma)) { e.preventDefault(); return; }
        if (f || e.target.closest('#modais form')) saindo = true;
    });

    // ── Resumo: recolher as unidades ──
    const recolher = $('[data-orc-recolher]');
    if (recolher) {
        const t = $('table.orc-res');
        const aplicar = on => {
            t.classList.toggle('so-contas', on);
            recolher.setAttribute('aria-pressed', on ? 'true' : 'false');
            $('span', recolher).textContent = on ? 'Mostrar as unidades' : 'Só as contas';
        };
        let on = false;
        try { on = localStorage.getItem('orc-so-contas') === '1'; } catch (err) { on = false; }
        aplicar(on);
        recolher.addEventListener('click', () => {
            on = !on;
            aplicar(on);
            try { localStorage.setItem('orc-so-contas', on ? '1' : '0'); } catch (err) { /* sem armazenamento */ }
        });
    }

    // ── Grades: edição em lote ──
    const ed = $('#orcEd');
    let saindo = false;
    const celulas = () => $$('#orcCorpo input.orc-in, #orcCorpo input.orc-flag');
    const valorDe = el => el.classList.contains('orc-flag') ? (el.checked ? '1' : '0') : el.value.trim();
    const origDe = el => el.classList.contains('orc-flag') ? (el.dataset.o || '0') : (el.dataset.o || '').trim();
    const mudou = el => valorDe(el) !== origDe(el);
    const pendentes = () => celulas().filter(mudou);

    function atualizar() {
        if (!ed) return;
        const n = pendentes().length;
        $('[data-orc-gravar]', ed).disabled = n === 0;
        $('[data-orc-descartar]', ed).disabled = n === 0;
        $('[data-orc-pend]', ed).textContent = n ? n + (n === 1 ? ' alteração pendente' : ' alterações pendentes') : '';
    }
    function marcar(el) {
        const td = el.closest('td');
        if (td) { td.classList.toggle('mudou', mudou(el)); td.classList.remove('erro'); td.removeAttribute('title'); }
        atualizar();
    }

    if (ed) {
        const corpo = $('#orcCorpo');
        corpo.addEventListener('input', e => { if (e.target.matches('input.orc-in, input.orc-flag')) marcar(e.target); });
        corpo.addEventListener('change', e => { if (e.target.matches('input.orc-flag')) marcar(e.target); });
        corpo.addEventListener('focusin', e => { if (e.target.matches('input.orc-in')) e.target.select(); });

        // Teclado: Enter/↓ desce, Shift+Enter/↑ sobe (mesma coluna), Esc desfaz.
        function vizinha(el, passo) {
            const td = el.closest('td');
            const tr = td.parentElement;
            const linhas = Array.from(tr.parentElement.rows);
            for (let i = linhas.indexOf(tr) + passo; i >= 0 && i < linhas.length; i += passo) {
                const c = linhas[i].cells[td.cellIndex];
                const inp = c && $('input.orc-in, input.orc-flag', c);
                if (inp) return inp;
            }
            return null;
        }
        corpo.addEventListener('keydown', e => {
            const el = e.target;
            if (!el.matches || !el.matches('input.orc-in, input.orc-flag')) return;
            let passo = 0;
            if (e.key === 'Enter') passo = e.shiftKey ? -1 : 1;
            else if (e.key === 'ArrowDown') passo = 1;
            else if (e.key === 'ArrowUp') passo = -1;
            else if (e.key === 'Escape' && el.classList.contains('orc-in')) {
                e.preventDefault();
                e.stopPropagation();
                el.value = el.dataset.o || '';
                marcar(el);
                return;
            }
            if (!passo) return;
            e.preventDefault();
            const v = vizinha(el, passo);
            if (v) v.focus();
        });

        // Colar do Excel: linhas por quebra, colunas por tabulação, a partir
        // da célula; as calculadas e as que passam da grade ficam de fora.
        corpo.addEventListener('paste', e => {
            const el = e.target.closest && e.target.closest('input.orc-in');
            if (!el) return;
            const txt = ((e.clipboardData || window.clipboardData).getData('text') || '').replace(/\r/g, '').replace(/\n+$/, '');
            if (!/[\t\n]/.test(txt)) return; // um valor só: colagem normal
            e.preventDefault();
            const td0 = el.closest('td');
            const tr0 = td0.parentElement;
            const linhas = Array.from(tr0.parentElement.rows);
            const r0 = linhas.indexOf(tr0);
            let n = 0, fora = 0;
            txt.split('\n').forEach((lin, i) => {
                lin.split('\t').forEach((val, j) => {
                    const tr = linhas[r0 + i];
                    const td = tr && tr.cells[td0.cellIndex + j];
                    const inp = td && $('input.orc-in', td);
                    if (!inp) { if (val.trim()) fora++; return; }
                    inp.value = val.trim();
                    marcar(inp);
                    n++;
                });
            });
            toast(n + ' célula(s) colada(s)' + (fora ? '; ' + fora + ' valor(es) ficaram de fora (célula calculada ou além da grade)' : '') + '. Confira e grave.', fora ? 'warning' : '');
        });

        const erros = $('[data-orc-erros]');
        async function gravar() {
            const els = pendentes();
            if (!els.length) { toast('Nenhuma alteração pendente.'); return; }
            const alteracoes = els.map(el => {
                const a = { g: el.dataset.g, u: el.dataset.u, i: el.dataset.i, m: Number(el.dataset.m || 0), v: valorDe(el), o: el.dataset.o || '' };
                if (el.dataset.t) a.t = true;
                return a;
            });
            const btn = $('[data-orc-gravar]', ed);
            btn.disabled = true;
            $('span', btn).textContent = 'Gravando…';
            let resp = null;
            try {
                const r = await fetch('/orcamento/' + encodeURIComponent(rev) + '/gravar', {
                    method: 'POST', credentials: 'same-origin',
                    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': CSRF },
                    body: JSON.stringify({ alteracoes }),
                });
                resp = await r.json().catch(() => null);
            } catch (err) { resp = null; }
            $('span', btn).textContent = 'Gravar alterações';
            if (resp && resp.ok) { saindo = true; location.reload(); return; }
            atualizar();
            erros.textContent = '';
            const tit = document.createElement('div');
            tit.className = 'font-semibold';
            tit.textContent = (resp && resp.msg) || 'Não foi possível gravar. Verifique a conexão e tente de novo; nada foi gravado.';
            erros.appendChild(tit);
            const ul = document.createElement('ul');
            let primeiro = null;
            ((resp && resp.erros) || []).forEach(er => {
                const el = els[er.n];
                if (!el) return;
                const td = el.closest('td');
                td.classList.add('erro');
                td.title = er.msg;
                primeiro = primeiro || el;
                const li = document.createElement('li');
                li.textContent = (el.getAttribute('aria-label') || '') + ': ' + er.msg;
                ul.appendChild(li);
            });
            if (ul.children.length) erros.appendChild(ul);
            erros.hidden = false;
            if (primeiro) primeiro.focus();
        }
        $('[data-orc-gravar]', ed).addEventListener('click', gravar);
        $('[data-orc-descartar]', ed).addEventListener('click', () => {
            if (!window.confirm('Descartar as alterações não gravadas?')) return;
            pendentes().forEach(el => {
                if (el.classList.contains('orc-flag')) el.checked = el.dataset.o === '1';
                else el.value = el.dataset.o || '';
                marcar(el);
            });
            erros.hidden = true;
        });
        document.addEventListener('keydown', e => {
            if ((e.ctrlKey || e.metaKey) && !e.altKey && (e.key === 's' || e.key === 'S')) { e.preventDefault(); gravar(); }
        });
        window.addEventListener('beforeunload', e => {
            if (!saindo && pendentes().length) { e.preventDefault(); e.returnValue = ''; }
        });
        document.addEventListener('click', e => {
            const a = e.target.closest('a[href]');
            if (!a || saindo || !pendentes().length || a.target === '_blank' || /\/(planilha|erp|frete-venda)$/.test(a.getAttribute('href'))) return;
            if (!window.confirm('Há alterações não gravadas nesta aba. Sair sem gravar?')) e.preventDefault();
            else saindo = true;
        });
        atualizar();
    }
})();
