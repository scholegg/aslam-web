/* Controle de Averbação (/averbacao): filtros (mês, unidade, status),
   lançamento na linha (Enter grava), detalhes do dia (ocorrências e notas,
   que abrem nos botões da linha) e o painel de importação. As gravações
   são formulários htmx que devolvem o dia inteiro; aqui fica só o
   comportamento da tela. */
(function () {
    'use strict';
    const $ = (sel, root) => (root || document).querySelector(sel);
    const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
    const form = $('#avbEstado');
    if (!form || !window.htmx) return;
    const corpo = $('#avbCorpo');
    const abertos = new Set(); // dias com os detalhes abertos

    function recarregar() { window.htmx.trigger(form, 'recarregar'); }
    function setS(s) { form.elements.s.value = s || ''; recarregar(); }

    // O endereço acompanha os filtros (recarregar a página mantém a vista).
    function lembrar() {
        const p = new URLSearchParams();
        ['c', 'u', 's'].forEach(k => { const v = form.elements[k] && form.elements[k].value; if (v) p.set(k, v); });
        history.replaceState(null, '', '/averbacao' + (p.toString() ? '?' + p : ''));
        const imp = $('#avbImportar');
        // O token vai na URL do envio de arquivo (o servidor não lê o corpo antes).
        if (imp) imp.action = '/averbacao/importar?c=' + encodeURIComponent(form.elements.c.value || '') + '&csrf=' + encodeURIComponent(imp.dataset.csrf || '');
    }
    form.addEventListener('submit', e => { e.preventDefault(); recarregar(); });
    $('#avbMes').addEventListener('change', () => { form.elements.s.value = ''; abertos.clear(); recarregar(); });
    $('#avbUnidade').addEventListener('change', recarregar);

    // Detalhes do dia: abre/fecha e continua aberto depois da gravação. As
    // notas carregam na primeira abertura.
    function mostrarDet(id, on) {
        const tr = $('tr[data-avb-det-de="' + id + '"]');
        if (tr) {
            tr.hidden = !on;
            const nfs = on && $('.avb-nfs', tr);
            if (nfs) window.htmx.trigger(nfs, 'avb-abrir');
        }
        $$('[data-avb-det="' + id + '"]').forEach(b => b.setAttribute('aria-expanded', on ? 'true' : 'false'));
        if (on) abertos.add(id); else abertos.delete(id);
    }
    corpo.addEventListener('click', e => {
        const card = e.target.closest('[data-avb-s]');
        if (card) { setS(card.dataset.avbS === form.elements.s.value ? '' : card.dataset.avbS); return; }
        if (e.target.closest('[data-avb-limpar]')) { setS(''); return; }
        const un = e.target.closest('[data-avb-u]');
        if (un) {
            const sel = form.elements.u;
            sel.value = sel.value === un.dataset.avbU ? '' : un.dataset.avbU;
            recarregar();
            return;
        }
        const det = e.target.closest('[data-avb-det]');
        if (det) { const id = det.dataset.avbDet; mostrarDet(id, !abertos.has(id)); }
    });
    // Enter grava o campo (como sair dele); Esc desfaz a digitação. No
    // formulário de ocorrência nova, Enter inclui.
    corpo.addEventListener('keydown', e => {
        const inp = e.target.closest && e.target.closest('input.avb-in');
        if (!inp || inp.closest('.avb-nova')) return;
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
            abertos.forEach(id => mostrarDet(id, true));
            lembrar();
        }
    });
    document.body.addEventListener('htmx:afterSettle', e => {
        const el = e.detail.elt;
        if (el && el.classList && el.classList.contains('avb-item') && abertos.has(el.dataset.id)) mostrarDet(el.dataset.id, true);
    });

    // Importar notas do ERP (acesso total): abre o painel do formulário.
    const btnImp = $('#avbImportarBtn'), imp = $('#avbImportar');
    if (btnImp && imp) {
        const abrirImp = on => { imp.hidden = !on; btnImp.setAttribute('aria-expanded', on ? 'true' : 'false'); if (on) $('input[type=file]', imp).focus(); };
        btnImp.addEventListener('click', () => abrirImp(imp.hidden));
        $('[data-avb-importar-fechar]', imp).addEventListener('click', () => abrirImp(false));
        imp.addEventListener('submit', () => {
            const b = $('button[type=submit]', imp);
            b.disabled = true;
            b.lastChild.textContent = 'Importando…';
        });
    }

    // Atualiza sozinha a cada 2 minutos, se ninguém está digitando.
    setInterval(() => {
        if (document.hidden || $('.avb-in:focus') || $('.tour') || (imp && !imp.hidden)) return;
        recarregar();
    }, 120000);
})();
