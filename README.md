# Aslam Web — Controle de Viagens

Reescrita do painel Aslam (add-in VSTO do Excel com WebView2) como sistema web:
Go no servidor, htmx e Tailwind CSS v4 no navegador, SQLite (WAL) como banco.

> **Em construção.** O backend (domínio, banco, importação de CSV/DANFE,
> migração e exportação .xlsx) compila e tem testes. Ainda faltam o `app.js`,
> o `cmd/aslam/main.go`, as páginas de login/administração e o build do CSS.

## Estrutura

| Pasta | Conteúdo |
|---|---|
| `internal/domain` | Mapa das 44 colunas (A:AR), regras de status por AE, fórmulas com vigência, semanas ISO, formatação pt-BR |
| `internal/store` | SQLite (um escritor, leitores concorrentes, cache por competência), usuários, sessões, auditoria, parâmetros, backup |
| `internal/ops` | Edição pelo painel, calculadora R$/t, importação de CSV e de DANFE |
| `internal/danfe` | Extração de texto do PDF (PDFium em WebAssembly) e parser da DANFE |
| `internal/planilha` | Migração da planilha antiga e exportação no layout A:AR |
| `internal/web` | Handlers HTTP, SSE (tempo real), dashboard analítico |
| `web/templates`, `web/static` | Templates HTML e assets (htmx, fontes) |
| `assets/app.css` | Entrada do Tailwind |

## Testes

```bash
go test ./...
```
