// Gera docs/Documentacao-Tecnica-Aslam.pdf a partir de documentacao.html.
//
//   node docs/tecnica/gerar-pdf.js [saida.pdf]
//
// Requer o Playwright com o Chromium (require('playwright')). Preenche a
// versão (commit) e a data, monta o Apêndice A (rotas HTTP) e o B
// (migrações) lendo o código, e imprime em A4 duas vezes: a primeira só para
// descobrir a página de cada título (com o pdftotext, do poppler-utils) e
// numerar o sumário. Sem o pdftotext, o sumário sai sem as páginas.
const fs = require('fs');
const os = require('os');
const path = require('path');
const { execFileSync } = require('child_process');
const { chromium } = require('playwright');

const dir = __dirname;
const raiz = path.resolve(dir, '..', '..');
const saida = path.resolve(process.argv[2] || path.join(raiz, 'docs', 'Documentacao-Tecnica-Aslam.pdf'));

const esc = s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const ler = p => fs.readFileSync(path.join(raiz, p), 'utf8');

// A versão do sistema: o último commit que mexeu no código ou na imagem (o
// mesmo que "aslam versao" mostra depois do deploy), com "+" se há alteração
// ainda não gravada nesses caminhos. Documentação e README não contam.
function versao() {
  try {
    const fora = ['--', 'cmd', 'internal', 'web', 'assets', 'go.mod', 'go.sum', 'Dockerfile', 'deploy', 'fly.toml'];
    const v = execFileSync('git', ['-C', raiz, 'log', '-1', '--format=%h', ...fora]).toString().trim();
    const sujo = execFileSync('git', ['-C', raiz, 'status', '--porcelain', '--untracked-files=no', ...fora]).toString().trim();
    return sujo ? v + '+' : v;
  } catch (e) {
    return 'desconhecida';
  }
}

function hoje() {
  const d = new Date();
  return d.toLocaleDateString('pt-BR', { timeZone: 'America/Sao_Paulo', day: '2-digit', month: '2-digit', year: 'numeric' });
}

// ─── Apêndice A: rotas ───────────────────────────────────────────────
function rotas() {
  const telas = {};
  for (const m of ler('internal/store/acessos.go').matchAll(/\{"(\w+)", "([^"]+)",/g)) telas[m[1]] = m[2];
  const nivel = { ver: 'Visualização', editar: 'Edição', total: 'Acesso total' };
  const fontes = [
    ['internal/web/server.go', 'Aslam: painel, mapa, relatórios e administração', null],
    ['internal/wms/webui/modulo.go', 'WMS de Expedição', 'wms'],
    ['internal/escoltas/webui/modulo.go', 'Controle de Escoltas', 'escoltas'],
    ['internal/averbacao/webui/modulo.go', 'Conferência da Averbação', 'averbacao'],
  ];
  let html = '';
  for (const [arq, titulo, mod] of fontes) {
    const linhas = [];
    for (const l of ler(arq).split('\n')) {
      const m = l.match(/mux\.Handle(?:Func)?\("(GET|POST|PUT|DELETE) ([^"]+)",\s*(.*)$/);
      if (!m) continue;
      let [, metodo, caminho, resto] = m;
      let obs = '';
      const ic = resto.indexOf('//');
      if (ic >= 0) { obs = resto.slice(ic + 2).trim(); resto = resto.slice(0, ic); }
      let acesso;
      let t;
      if ((t = resto.match(/s\.tela\("(\w+)",\s*(ver|editar|total)/))) acesso = `${telas[t[1]] || t[1]} · ${nivel[t[2]]}`;
      else if (/s\.authAllowPwd/.test(resto)) acesso = 'Sessão (também com troca de senha pendente)';
      else if (/s\.logado/.test(resto)) acesso = 'Sessão';
      else if (mod === 'wms' && /^\s*adm\(/.test(resto)) acesso = 'WMS · administrador';
      else if (mod === 'wms' && /^\s*g\(/.test(resto)) acesso = 'WMS · conforme o grupo';
      else if (mod && (t = resto.match(/^\s*(ver|editar|total)\(/))) acesso = `${telas[mod] || mod} · ${nivel[t[1]]}`;
      else acesso = 'Público';
      linhas.push(`<tr><td class="mono">${metodo}</td><td class="mono" style="white-space:normal">${esc(caminho)}</td><td>${esc(acesso)}</td><td>${esc(obs)}</td></tr>`);
    }
    html += `<h4>${esc(titulo)} <span style="font-weight:400;color:var(--tinta-3)">(${linhas.length} rotas · <code>${esc(arq)}</code>)</span></h4>
<table class="compacta"><thead><tr><th style="width:7%">Método</th><th style="width:36%">Caminho</th><th style="width:27%">Acesso</th><th>Observação no código</th></tr></thead><tbody>${linhas.join('')}</tbody></table>`;
  }
  return html;
}

// ─── Apêndice B: migrações ───────────────────────────────────────────
function migracoes() {
  const bancos = [
    ['aslam.db', 'internal/store/migrations'],
    ['fiscal.db', 'internal/store/migracoes_fiscal'],
    ['wms.db', 'internal/wms/banco/migracoes'],
    ['escoltas.db', 'internal/escoltas/migracoes'],
    ['clientes.db', 'internal/clientes/migracoes'],
    ['rastreio.db', 'internal/rastreio/migracoes'],
  ];
  let html = '';
  for (const [banco, pasta] of bancos) {
    const arqs = fs.readdirSync(path.join(raiz, pasta)).filter(f => f.endsWith('.sql')).sort();
    const linhas = arqs.map(f => {
      const comentario = [];
      for (const l of ler(path.join(pasta, f)).split('\n')) {
        if (/^\s*--/.test(l)) comentario.push(l.replace(/^\s*--\s?/, '').trim());
        else if (l.trim() === '' && comentario.length === 0) continue;
        else break;
      }
      let txt = comentario.join(' ').replace(/\s+/g, ' ').trim();
      const frase = txt.match(/^(.+?\.)(\s|$)/);
      if (frase) txt = frase[1];
      if (txt.length > 190) txt = txt.slice(0, 187).replace(/\s+\S*$/, '') + '…';
      return `<tr><td class="mono">${esc(f.replace(/\.sql$/, ''))}</td><td>${esc(txt || '—')}</td></tr>`;
    });
    html += `<h4>${esc(banco)} <span style="font-weight:400;color:var(--tinta-3)">(${arqs.length} migrações · <code>${esc(pasta)}</code>)</span></h4>
<table class="compacta"><thead><tr><th style="width:30%">Arquivo</th><th>Descrição (primeira frase do comentário)</th></tr></thead><tbody>${linhas.join('')}</tbody></table>`;
  }
  return html;
}

// ─── Impressão ───────────────────────────────────────────────────────
function paginasDosTitulos(pdf) {
  let texto;
  try {
    texto = execFileSync('pdftotext', ['-enc', 'UTF-8', pdf, '-']).toString();
  } catch (e) {
    console.warn('aviso: sem o pdftotext, o sumário sai sem as páginas');
    return null;
  }
  const pags = {};
  texto.split('\f').forEach((pg, i) => {
    for (const m of pg.matchAll(/@@([\w-]+)@@/g)) if (!(m[1] in pags)) pags[m[1]] = i + 1;
  });
  return pags;
}

(async () => {
  let html = fs.readFileSync(path.join(dir, 'documentacao.html'), 'utf8')
    .replaceAll('{{VERSAO}}', esc(versao()))
    .replaceAll('{{DATA}}', esc(hoje()))
    .replace('<!--ROTAS-->', rotas())
    .replace('<!--MIGRACOES-->', migracoes());
  // Na pasta do fonte, para os prints (img/) serem achados pelo caminho relativo.
  const tmpHtml = path.join(dir, '.documentacao-gerada.html');
  const tmpPdf = path.join(os.tmpdir(), `aslam-doc-${process.pid}.pdf`);
  fs.writeFileSync(tmpHtml, html);

  const b = await chromium.launch();
  try {
    const p = await b.newPage();
    await p.goto('file://' + tmpHtml, { waitUntil: 'load' });
    await p.evaluate(() => document.fonts.ready);

    // Sumário com "00" no lugar da página e uma marca invisível em cada título.
    await p.evaluate(() => {
      const toc = document.getElementById('toc');
      const itens = [];
      document.querySelectorAll('section.cap').forEach(sec => {
        const h2 = sec.querySelector('h2');
        itens.push({ el: h2, id: sec.id, nivel: 1 });
        sec.querySelectorAll('h3[id]').forEach(h3 => itens.push({ el: h3, id: h3.id, nivel: 2 }));
      });
      for (const it of itens) {
        const n = it.el.querySelector('.n');
        const titulo = [...it.el.childNodes].filter(x => !(x.classList && x.classList.contains('n'))).map(x => x.textContent).join('').trim();
        const li = document.createElement('li');
        li.className = 'n' + it.nivel;
        li.innerHTML = `<span class="num"></span><a></a><span class="pontos"></span><span class="pg" data-pg="${it.id}">00</span>`;
        li.querySelector('.num').textContent = n ? n.textContent : '';
        li.querySelector('a').textContent = titulo;
        li.querySelector('a').href = '#' + it.id;
        toc.appendChild(li);
        const marca = document.createElement('span');
        marca.className = 'marca-pg';
        marca.textContent = `@@${it.id}@@`;
        it.el.style.position = 'relative';
        it.el.appendChild(marca);
      }
    });
    const opcoes = { preferCSSPageSize: true, printBackground: true, tagged: true, outline: true };
    await p.pdf({ ...opcoes, path: tmpPdf });
    const pags = paginasDosTitulos(tmpPdf);

    await p.evaluate(pags => {
      document.querySelectorAll('.marca-pg').forEach(m => m.remove());
      document.querySelectorAll('[data-pg]').forEach(el => {
        el.textContent = pags && pags[el.dataset.pg] ? String(pags[el.dataset.pg]) : '';
      });
    }, pags);
    fs.mkdirSync(path.dirname(saida), { recursive: true });
    await p.pdf({ ...opcoes, path: saida });
    console.log('PDF gerado:', path.relative(process.cwd(), saida));
  } finally {
    await b.close();
    fs.rmSync(tmpHtml, { force: true });
    fs.rmSync(tmpPdf, { force: true });
  }
})().catch(e => { console.error(e); process.exit(1); });
