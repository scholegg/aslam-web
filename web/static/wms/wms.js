// ─────────────────────────────────────────────────────────────
//  WMS EXPEDIÇÃO — comportamento da tela /wms
//
//  O app.js do Aslam já cuida de CSRF, toast, pilha de modais e menu.
//  Aqui fica só o que é do WMS: filtros, apontamento com confirmação,
//  painel da carga, tempo real próprio (/wms/eventos), recarga
//  periódica (permanência ao vivo) e o sinal do modo manutenção.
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

    // Confirmações dos formulários htmx do WMS (apontar e excluir): o
    // evento htmx:confirm segura a requisição até a resposta do usuário.
    document.addEventListener('htmx:confirm', e => {
        const elt = e.detail.elt;
        if (!elt || !elt.closest) return;
        const ap = elt.closest('[data-apontar-form]');
        const cf = elt.closest('[data-wms-confirm]');
        let pergunta = '';
        if (ap) pergunta = 'Apontar ' + ap.dataset.apontarForm + ' agora? A hora gravada é a do servidor e só o administrador corrige.';
        else if (cf) pergunta = cf.dataset.wmsConfirm;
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
        document.addEventListener('focusout', () => setTimeout(() => { if (pendente && !digitando()) recarregar(); }, 50));
        const recarregarLogo = debounce(recarregar, 350);

        function aplicar(mudancas, manterPagina) {
            Object.keys(mudancas).forEach(k => { if (campo(k)) campo(k).value = mudancas[k]; });
            if (!manterPagina) campo('p').value = '1';
            atualizarExportar();
            recarregar();
        }

        function atualizarExportar() {
            const a = $('#wmsExportar');
            if (!a) return;
            const fd = new FormData(form);
            fd.delete('p');
            a.href = '/wms/exportar?' + new URLSearchParams(fd).toString();
        }

        // Período
        form.addEventListener('click', e => {
            const chip = e.target.closest('[data-periodo]');
            if (!chip) return;
            $$('[data-periodo]', form).forEach(c => c.classList.toggle('on', c === chip));
            const per = chip.dataset.periodo;
            $('.wms-datas', form).hidden = per !== 'periodo';
            aplicar({ per: per });
            if (per === 'periodo') campo('de').focus();
        });
        form.addEventListener('change', e => {
            if (e.target.name === 'u') aplicar({});
        });
        const datas = debounce(() => {
            const ok = v => /^\d{2}\/\d{2}\/\d{4}$/.test(v);
            if (ok(campo('de').value) && ok(campo('ate').value)) aplicar({});
        }, 500);
        ['de', 'ate'].forEach(n => campo(n).addEventListener('input', datas));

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
        let clientId = '';
        document.addEventListener('htmx:configRequest', e => { clientId = e.detail.headers['X-Client-Id'] || clientId; }, { once: false });
        if (window.EventSource) {
            const es = new EventSource('/wms/eventos');
            es.addEventListener('open', () => { if (status) { status.textContent = '● ao vivo'; status.style.color = ''; } });
            es.addEventListener('error', () => { if (status) { status.textContent = '○ reconectando…'; status.style.color = '#F59E0B'; } });
            es.addEventListener('wms', ev => {
                let d;
                try { d = JSON.parse(ev.data); } catch (err) { return; }
                if (d.origem && d.origem === clientId) return; // esta aba já se atualizou
                recarregarLogo();
                avisarPainel(d);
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

        // Permanência ao vivo e indicadores "agora": recarga a cada minuto.
        setInterval(() => { if (!document.hidden && !$('#modais > .overlay')) recarregar(); }, 60000);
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

    document.addEventListener('DOMContentLoaded', () => {
        if (page === 'wms') initTela();
        if (page.indexOf('wms_admin') === 0) {
            const box = document.querySelector('[data-sinal-admin]');
            if (box) iniciarSinal(Number(box.dataset.sinalAdmin) || 45);
        }
    });
})();
