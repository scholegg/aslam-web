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
