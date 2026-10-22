/* Controle de Escoltas (/escoltas): filtros (mês, situação, busca), edição
   na linha (Enter grava), documentos da viagem (abre e fecha na coluna
   Viagem) e a reserva de nº SLC. As gravações são formulários htmx que
   devolvem a escolta inteira; aqui fica só o comportamento da tela. */
(function () {
    'use strict';
    const $ = (sel, root) => (root || document).querySelector(sel);
    const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
    const form = $('#escEstado');
    if (!form || !window.htmx) return;
    const corpo = $('#escCorpo');
    const busca = $('#escBusca');
    const limpar = $('#escBuscaLimpar');
    const abertos = new Set(); // escoltas com os documentos abertos

    function recarregar() { window.htmx.trigger(form, 'recarregar'); }
    function setS(s) { form.elements.s.value = s || ''; recarregar(); }

    // O endereço acompanha os filtros (recarregar a página mantém a vista).
    function lembrar() {
        const p = new URLSearchParams();
        ['c', 'q', 's'].forEach(k => { const v = form.elements[k] && form.elements[k].value; if (v) p.set(k, v); });
        history.replaceState(null, '', '/escoltas' + (p.toString() ? '?' + p : ''));
    }

    let espera = null;
    busca.addEventListener('input', () => {
        limpar.classList.toggle('show', !!busca.value);
        clearTimeout(espera);
        espera = setTimeout(recarregar, 300);
    });
    limpar.addEventListener('click', () => { busca.value = ''; limpar.classList.remove('show'); recarregar(); busca.focus(); });
    form.addEventListener('submit', e => { e.preventDefault(); recarregar(); });
    $('#escMes').addEventListener('change', () => { form.elements.s.value = ''; recarregar(); });

    // Documentos da viagem: abre/fecha e continua aberto depois da gravação.
    function mostrarDocs(id, on) {
        const tr = $('tr[data-esc-docs-de="' + id + '"]');
        const bt = $('[data-esc-docs="' + id + '"]');
        if (tr) tr.hidden = !on;
        if (bt) bt.setAttribute('aria-expanded', on ? 'true' : 'false');
        if (on) abertos.add(id); else abertos.delete(id);
    }
    corpo.addEventListener('click', e => {
        const card = e.target.closest('[data-esc-s]');
        if (card) { setS(card.dataset.escS === form.elements.s.value ? '' : card.dataset.escS); return; }
        if (e.target.closest('[data-esc-limpar]')) { setS(''); return; }
        const docs = e.target.closest('[data-esc-docs]');
        if (docs) { const id = docs.dataset.escDocs; mostrarDocs(id, !abertos.has(id)); }
    });
    // Enter grava o campo (como sair dele); Esc desfaz a digitação.
    corpo.addEventListener('keydown', e => {
        const inp = e.target.closest && e.target.closest('input.esc-in');
        if (!inp) return;
        if (e.key === 'Enter') { e.preventDefault(); inp.blur(); }
        else if (e.key === 'Escape') {
            const orig = inp.form && inp.form.elements.orig;
            if (orig) inp.value = orig.value;
            inp.blur();
        }
    });
    document.body.addEventListener('htmx:afterSwap', e => {
        const t = e.detail.target;
        if (t === corpo) {
            abertos.forEach(id => mostrarDocs(id, true));
            lembrar();
        } else if (t && t.classList && t.classList.contains('esc-item')) {
            // a escolta trocada: o elemento novo entra no lugar do alvo
            const id = t.dataset.id;
            if (abertos.has(id)) mostrarDocs(id, true);
        }
    });
    document.body.addEventListener('htmx:afterSettle', e => {
        const el = e.detail.elt;
        if (el && el.classList && el.classList.contains('esc-item') && abertos.has(el.dataset.id)) mostrarDocs(el.dataset.id, true);
    });
    document.body.addEventListener('esc-recarregar', recarregar);

    // ── Filtro por coluna, como em Administração → Dados completos ──
    // Só esconde escoltas na tela (a busca e o filtro de situação continuam
    // no servidor). Vale na hora em que é aplicado: uma escolta editada
    // depois não some. Os filtros de cada mês ficam na aba do navegador.
    const filtros = new Map(); // coluna (data-key) → Set dos valores aceitos
    const MAX_ITENS = 1500;
    const coll = new Intl.Collator('pt-BR', { numeric: true, sensitivity: 'base' });
    const semAcento = t => t.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();
    const chaveSessao = () => 'aslam-escoltas-filtros:' + (form.elements.c.value || '');
    let painel = null;

    const colunas = () => $$('.esc-table thead th[data-key]', corpo);
    const itens = () => $$('.esc-table tbody.esc-item', corpo);
    // O valor da célula como a tela mostra: o seletor, o campo ou o texto.
    function valorCelula(td) {
        if (!td) return '';
        const sel = $('select', td);
        if (sel) return sel.options[sel.selectedIndex] ? sel.options[sel.selectedIndex].text.trim() : '';
        const inp = $('input[name="valor"]', td);
        if (inp) return inp.value.trim();
        const ro = $('.esc-ro, .pill', td);
        const t = (ro || td).textContent.trim();
        return t === '—' ? '' : t;
    }
    function valorDe(item, key) {
        const i = colunas().findIndex(th => th.dataset.key === key);
        const tr = $('tr.esc-linha', item);
        return i < 0 || !tr ? '' : valorCelula(tr.cells[i]);
    }
    function passa(item, ignorar) {
        for (const [key, aceitos] of filtros) {
            if (key !== ignorar && !aceitos.has(valorDe(item, key))) return false;
        }
        return true;
    }
    function aplicarFiltros() {
        const todos = itens();
        let visiveis = 0;
        todos.forEach(it => {
            const ok = passa(it, null);
            it.classList.toggle('filtrada', !ok);
            if (ok) visiveis++;
        });
        colunas().forEach(th => th.classList.toggle('filtrado', filtros.has(th.dataset.key)));
        const qtd = $('#escQtd');
        if (qtd) {
            if (qtd.dataset.servidor == null) qtd.dataset.servidor = qtd.textContent;
            qtd.textContent = filtros.size ? visiveis + ' de ' + todos.length : qtd.dataset.servidor;
        }
        const lim = $('[data-esc-limpar-colunas]', corpo);
        if (lim) lim.classList.toggle('show', filtros.size > 0);
        try {
            if (filtros.size) {
                const salvo = {};
                filtros.forEach((aceitos, k) => { salvo[k] = Array.from(aceitos); });
                sessionStorage.setItem(chaveSessao(), JSON.stringify(salvo));
            } else sessionStorage.removeItem(chaveSessao());
        } catch (err) { /* sem sessionStorage: o filtro só não volta depois de recarregar */ }
    }
    function lerFiltrosSalvos() {
        filtros.clear();
        try {
            const salvo = JSON.parse(sessionStorage.getItem(chaveSessao()) || 'null');
            if (salvo && typeof salvo === 'object') Object.keys(salvo).forEach(k => {
                if (Array.isArray(salvo[k])) filtros.set(k, new Set(salvo[k].map(String)));
            });
        } catch (err) { /* sessionStorage indisponível ou corrompido: começa sem filtro */ }
    }

    // Ordem na lista: datas e números pelo valor, o resto em ordem
    // alfabética; as vazias por último.
    function chaveOrdem(v, tipo) {
        if (tipo === 'data') {
            const m = v.match(/^(\d{1,2})\/(\d{1,2})\/(\d{4})/);
            if (m) return m[3] + m[2].padStart(2, '0') + m[1].padStart(2, '0');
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
        if (painel.btn.isConnected) painel.btn.setAttribute('aria-expanded', 'false');
        painel = null;
    }
    function abrirFiltro(th) {
        const key = th.dataset.key;
        if (painel && painel.key === key) { fecharFiltro(); return; }
        fecharFiltro();
        const btn = $('[data-filtro]', th);
        const nome = th.firstChild ? th.firstChild.textContent.trim() : key;
        // A lista traz os valores das escoltas que passam nos OUTROS filtros.
        const qtd = new Map();
        itens().forEach(it => {
            if (!passa(it, key)) return;
            const v = valorDe(it, key);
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
        const fbusca = $('.dfp-busca', el), lista = $('.dfp-lista', el), nota = $('.dfp-nota', el);
        const todos = $('.dfp-todos input', el), btnAplicar = $('[data-f="aplicar"]', el);
        const naBusca = () => {
            const q = semAcento(fbusca.value.trim());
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
            const q = fbusca.value.trim();
            // Com pesquisa, valem só os itens encontrados e marcados (como no Excel).
            const aceitos = new Set((q ? naBusca() : valores).filter(v => marcado.get(v)));
            if (!aceitos.size) return;
            if (!q && aceitos.size === valores.length) filtros.delete(key);
            else filtros.set(key, aceitos);
            fecharFiltro();
            aplicarFiltros();
        }
        let espera = null;
        todos.addEventListener('change', () => { naBusca().forEach(v => marcado.set(v, todos.checked)); desenhar(); });
        fbusca.addEventListener('input', () => { clearTimeout(espera); espera = setTimeout(desenhar, 120); });
        el.addEventListener('click', e => {
            const b = e.target.closest('[data-f]');
            if (!b) return;
            if (b.dataset.f === 'aplicar') aplicar();
            else if (b.dataset.f === 'cancelar') { fecharFiltro(); btn.focus(); }
            else if (b.dataset.f === 'limpar') { filtros.delete(key); fecharFiltro(); aplicarFiltros(); btn.focus(); }
        });
        el.addEventListener('keydown', e => {
            if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); fecharFiltro(); btn.focus(); }
            else if (e.key === 'Enter' && e.target === fbusca) { e.preventDefault(); aplicar(); }
        });
        painel = { el, btn, key };
        btn.setAttribute('aria-expanded', 'true');
        document.body.appendChild(el);
        desenhar();
        posicionarFiltro();
        fbusca.focus();
    }
    // O painel acompanha o funil quando a tabela rola; se o funil sair da
    // área visível da tabela, o painel fecha.
    function posicionarFiltro() {
        if (!painel) return;
        const area = $('.esc-tabela-card .tscroll', corpo);
        if (!painel.btn.isConnected || !area) { fecharFiltro(); return; }
        const r = painel.btn.getBoundingClientRect(), a = area.getBoundingClientRect();
        if (r.right < a.left || r.left > a.right) { fecharFiltro(); return; }
        const el = painel.el, w = el.offsetWidth, h = el.offsetHeight;
        el.style.left = Math.max(8, Math.min(r.right - w, window.innerWidth - w - 8)) + 'px';
        el.style.top = Math.max(8, Math.min(r.bottom + 4, window.innerHeight - h - 8)) + 'px';
    }
    corpo.addEventListener('click', e => {
        const fb = e.target.closest('[data-filtro]');
        if (fb) { e.stopPropagation(); abrirFiltro(fb.closest('th')); return; }
        if (e.target.closest('[data-esc-limpar-colunas]')) { filtros.clear(); fecharFiltro(); aplicarFiltros(); }
    }, true);
    document.addEventListener('mousedown', e => {
        if (painel && !painel.el.contains(e.target) && !e.target.closest('[data-filtro]')) fecharFiltro();
    });
    corpo.addEventListener('scroll', posicionarFiltro, { passive: true, capture: true });
    window.addEventListener('resize', posicionarFiltro);
    // A tabela recarregada (mês, busca, situação, a cada 2 minutos) volta
    // com os filtros do mês. Depois da acomodação do htmx: nela ele devolve
    // às escoltas (que têm id) a classe que veio do servidor.
    document.body.addEventListener('htmx:afterSettle', e => {
        if (e.detail.target !== corpo) return;
        fecharFiltro();
        lerFiltrosSalvos();
        aplicarFiltros();
    });
    lerFiltrosSalvos();
    if (filtros.size) aplicarFiltros();

    // Reservar nº SLC (acesso total).
    const reservar = $('#escReservar');
    if (reservar) {
        reservar.addEventListener('click', () => {
            const n = window.prompt('Quantos nº SLC reservar? (de 1 a 50)', '1');
            if (n == null) return;
            window.htmx.ajax('POST', '/escoltas/reservar', { values: { n: n.trim(), c: form.elements.c.value }, swap: 'none' });
        });
    }

    // Atualiza sozinha a cada 2 minutos, se ninguém está digitando.
    setInterval(() => {
        if (document.hidden || $('.esc-in:focus') || $('.tour')) return;
        recarregar();
    }, 120000);
})();
