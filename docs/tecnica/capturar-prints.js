// Captura os prints da documentação técnica numa instância de TESTE do Aslam,
// com dados fictícios (nunca a produção).
//   node docs/tecnica/capturar-prints.js http://127.0.0.1:8096 usuario senha
// Grava em docs/tecnica/img/. Requer o Playwright com o Chromium.
const path = require('path');
const { chromium } = require('playwright');

(async () => {
  const [base = 'http://127.0.0.1:8096', login = 'admin', senha] = process.argv.slice(2);
  if (!senha) { console.error('uso: node capturar-prints.js URL usuario senha'); process.exit(2); }
  const out = path.join(__dirname, 'img');
  const b = await chromium.launch({ args: ['--lang=pt-BR'] });
  const ctx = await b.newContext({ viewport: { width: 1440, height: 860 }, deviceScaleFactor: 1.5, locale: 'pt-BR', timezoneId: 'America/Sao_Paulo' });
  const p = await ctx.newPage();
  const erros = []; p.on('pageerror', e => erros.push(e.message));

  const shot = async (n, sel) => {
    await p.waitForTimeout(600);
    const op = { path: `${out}/${n}.jpg`, type: 'jpeg', quality: 86 };
    if (sel) await p.locator(sel).last().screenshot(op);
    else await p.screenshot(op);
    console.log('ok', n);
  };
  const pular = async () => { try { await p.waitForSelector('.tour-pular', { timeout: 2500 }); await p.click('.tour-pular'); await p.waitForTimeout(300); } catch (e) {} };
  const abrir = async (url, espera = 1200) => { await p.goto(base + url); await p.waitForTimeout(espera); await pular(); };

  // Entrada
  await p.goto(base + '/entrar'); await shot('01-entrar', 'form');
  await p.goto(base + '/primeiro-acesso'); await shot('02-primeiro-acesso', 'form');
  await p.goto(base + '/entrar');
  await p.fill('input[name="login"]', login); await p.fill('input[name="senha"]', senha);
  await Promise.all([p.waitForNavigation(), p.click('button[type="submit"]')]);

  await abrir('/'); await shot('10-painel');
  await abrir('/mapa', 2200); await shot('11-mapa');
  await abrir('/relatorios', 1500); await shot('12-relatorios');
  await abrir('/wms?u=*', 1500); await shot('20-wms');
  await abrir('/escoltas', 1500); await shot('21-escoltas');
  await abrir('/averbacao'); await shot('22-averbacao');
  await abrir('/admin/usuarios');
  // A grade de acessos de um usuário (o segundo da lista).
  await p.locator('details.user-acc summary').nth(1).click(); await p.waitForTimeout(600);
  await shot('30b-grade-acessos', 'details.user-acc[open]');
  // Dados completos e Dados Fiscais: abre o mês mais recente da lista.
  await abrir('/admin/dados'); await p.locator('a.dados-mes').last().click(); await p.waitForTimeout(1500); await pular(); await shot('31-dados-completos');
  await abrir('/admin/fiscais'); await p.locator('a.dados-mes').last().click(); await p.waitForTimeout(1500); await pular(); await shot('32-dados-fiscais');
  await abrir('/admin/clientes'); await shot('33-clientes');
  await abrir('/admin/auditoria'); await shot('34-auditoria');
  await abrir('/admin/acessos'); await shot('35-acessos');
  await abrir('/admin/parametros'); await shot('36-parametros');
  await abrir('/wms/admin/permissoes'); await shot('23-wms-permissoes');
  if (erros.length) console.log('erros na página:', erros);
  await b.close();
})();
