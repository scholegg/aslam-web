/* Conferência da Averbação (/averbacao): o envio do relatório e a
   conferência são htmx; aqui ficam o averbado (Enter recalcula, Esc desfaz),
   as notas do dia (abrem na linha), os filtros de situação e unidade (só na
   tela) e o foco, que volta ao campo certo depois de cada recálculo. Nada é
   guardado: os dados lidos vão e voltam assinados no formulário. */
(function () {
    'use strict';
    const $ = (sel, root) => (root || document).querySelector(sel);
    const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
    const res = $('#avbResultado');
    if (!res || !window.htmx) return;
    const abertos = new Set(); // dias com as notas abertas
    let sit = '', unidade = '', foco = null;

    function mostrarDet(id, on) {
        const tr = $('tr[data-avb-det-de="' + id + '"]', res);
        if (tr) tr.hidden = !on;
        $$('[data-avb-det="' + id + '"]', res).forEach(b => b.setAttribute('aria-expanded', on ? 'true' : 'false'));
        if (on) abertos.add(id); else abertos.delete(id);
    }
    // Filtros só da tela: situação (botões) e unidade (seletor).
    function filtrar() {
        $$('tbody.avb-item', res).forEach(tb => {
            tb.hidden = (sit && tb.dataset.sit !== sit) || (unidade && tb.dataset.u !== unidade);
        });
        $$('[data-avb-sit]', res).forEach(b => {
            const on = b.dataset.avbSit === sit;
            b.classList.toggle('on', on);
            b.setAttribute('aria-pressed', on ? 'true' : 'false');
        });
        const sel = $('[data-avb-u]', res);
        if (sel) sel.value = unidade;
    }

    res.addEventListener('click', e => {
        const det = e.target.closest('[data-avb-det]');
        if (det) { const id = det.dataset.avbDet; mostrarDet(id, !abertos.has(id)); return; }
        const b = e.target.closest('[data-avb-sit]');
        if (b) { sit = b.dataset.avbSit === sit ? '' : b.dataset.avbSit; filtrar(); }
    });
    // O seletor de unidade não recalcula: o "change" para aqui.
    res.addEventListener('change', e => {
        if (e.target.matches('[data-avb-u]')) { e.stopPropagation(); unidade = e.target.value; filtrar(); }
    }, true);
    // Enter recalcula (como sair do campo) sem enviar o formulário do PDF;
    // Esc desfaz a digitação.
    res.addEventListener('keydown', e => {
        const inp = e.target.closest && e.target.closest('input.avb-in-av');
        if (!inp) return;
        if (e.key === 'Enter') { e.preventDefault(); inp.blur(); }
        else if (e.key === 'Escape') { inp.value = inp.defaultValue; inp.blur(); }
    });
    document.body.addEventListener('htmx:beforeRequest', e => {
        if (!res.contains(e.detail.elt) && e.detail.elt.id !== 'avbEnvio') return;
        const a = document.activeElement;
        foco = a && a.name && a.name.startsWith('av:') ? a.name : null;
        if (e.detail.elt.id === 'avbEnvio') { abertos.clear(); sit = ''; unidade = ''; foco = null; }
    });
    document.body.addEventListener('htmx:afterSettle', e => {
        if (e.detail.target !== res) return;
        abertos.forEach(id => mostrarDet(id, true));
        filtrar();
        if (foco) {
            const inp = $('input[name="' + CSS.escape(foco) + '"]', res);
            if (inp) { inp.focus(); inp.select(); }
        }
    });
    // Campo com arquivo escolhido fica em verde; depois de conferir, os
    // campos voltam vazios.
    const envio = $('#avbEnvio');
    const marcarCampos = () => $$('input[type=file]', envio).forEach(i => {
        const campo = i.closest('.avb-campo');
        if (campo) campo.classList.toggle('tem-arquivo', i.files && i.files.length > 0);
    });
    if (envio) {
        envio.addEventListener('change', marcarCampos);
        envio.addEventListener('htmx:afterRequest', e => {
            if (e.detail.successful) { $('#avbArquivo').value = ''; $('#avbATM').value = ''; marcarCampos(); }
        });
    }
})();
