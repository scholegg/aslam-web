# Aslam Web — Controle de Viagens

Reescrita do painel Aslam (add-in VSTO do Excel com WebView2) como sistema web.

- **Servidor:** Go, com páginas renderizadas no servidor e fragmentos para o htmx
- **Navegador:** htmx 2, Tailwind CSS v4 e um `app.js` em JavaScript puro (CSP estrita, sem `eval` e sem script inline)
- **Banco:** SQLite em modo WAL, com um escritor e leitores concorrentes, mais cache por competência
- **Tempo real:** Server-Sent Events, para que uma alteração apareça nas outras telas abertas em menos de 1 s
- **Deploy:** um executável estático com tudo embutido (templates, CSS, fontes, PDFium em WebAssembly)

## Rodar localmente

```bash
make dev                 # ou ./build.ps1 dev no Windows
go run ./cmd/aslam usuario criar -login admin -nome "Administrador" -perfil admin
```

Abra http://127.0.0.1:8080.

Para publicar:

- **Fly.io:** siga [deploy/FLY.md](deploy/FLY.md). Usa uma máquina em São Paulo e réplica contínua do banco no Tigris.
- **VPS própria:** siga [deploy/INSTALACAO.md](deploy/INSTALACAO.md).

| Comando | O que faz |
|---|---|
| `aslam serve` | sobe o site (configuração em `deploy/aslam.env.example`) |
| `aslam usuario criar` / `senha` | cria usuário ou redefine senha |
| `aslam importar-planilha -arquivo X.xlsx [-ano 2026] [-simular]` | importa a pasta de trabalho antiga ou uma planilha parecida (sem `-ano`, o ano vem das datas) |
| `aslam backup -destino arquivo.db` | cópia consistente do banco |

## O que foi preservado

Tudo o que o painel antigo fazia, com as mesmas regras:

- **Status por AE.** Cada viagem tem um único status, que decide os cards, os filtros e o dashboard. A ordem de prioridade é: Em atraso ou Possível atraso pelo 1º documento, depois Alerta 48h, Em viagem, Entregue e, por fim, Aguardando descarga.
- **Importação de CSV.** Escolha do mês pela Previsão de Início, casamento por Documento, preservação de linha com Saída preenchida e Revisada = 0 nas linhas novas. Depois da importação, preenche Motivo, Local e Área e recalcula as semanas ISO pela menor data da AE.
- **Importação de DANFE.** Chave de acesso, protocolo, peso bruto/líquido e pedido; pares de venda e remessa; desempate pelo mês do protocolo e pela placa; soma do peso por linha.
- **Painéis de edição.** Datas (correção de previsão só com Revisada = 0), observações, devolução, descarga e calculadora R$/t, que grava no histórico e na Valor Dif Descarga.
- **Painel de alertas.** Aberto pelo card Alertas 48h; o painel de atrasos do Ctrl+Alt+A foi removido.
- **Busca e filtros.** As palavras-chave `REVISADA`, `S31` e `S32`, além dos tooltips de datas e observações.
- **Dashboard completo.** KPIs com variação contra o mês anterior, evolução, mapa, transportadoras, operação no cliente, semana de entrega, movimentações, Liberação de veículos e Descargas e diárias (mês × mês).

## O que mudou de propósito

| Antes (Excel) | Agora |
|---|---|
| Abas JANEIRO..DEZEMBRO, sem ano | Competência mês + ano, com histórico de vários anos |
| Sem login | Login com perfis (operador/administrador/visualização/visualização + relatórios) e auditoria de cada alteração |
| — | Mapa de viagens (administrador e perfis de visualização): viagens por estado de destino, um caminhão por viagem aberta e o balão das diárias correndo |
| — | Usuário pode ser cadastrado sem senha: no primeiro acesso, digita o login e cadastra a própria senha (duas vezes) |
| — | Administração → Importar planilha aceita planilhas parecidas: menos colunas, outra ordem, cabeçalho fora da 1ª linha, abas sem nome de mês |
| 800/24 e +2 dias fixos nas fórmulas | Diária, franquia e alerta editáveis com vigência; a viagem usa o valor da data de chegada |
| Sem Chegada, Data/Hora Início mostrava 01/01/1900 | Fica vazia, e a viagem conta como "Sem diárias" |
| Importação gravava linha a linha | Transação única: ou entra tudo, ou nada muda |
| Um operador por vez | Vários usuários; uma alteração concorrente no mesmo campo é recusada, com aviso |
| Ctrl+N importava CSV | Ctrl+Alt+N (o navegador reserva o Ctrl+N) |
| Botões de janela do Excel e Ctrl+M | Removidos (não existem no navegador) |
| — | Exportação .xlsx por mês ou ano, no mesmo layout A:AR |

## Estrutura

| Pasta | Conteúdo |
|---|---|
| `cmd/aslam` | Executável: servidor e comandos de administração |
| `internal/domain` | Mapa das 44 colunas (A:AR), regras de status, fórmulas, semanas ISO, formatação pt-BR |
| `internal/store` | SQLite, migrações, usuários, sessões, auditoria, parâmetros, backup |
| `internal/ops` | Edição, calculadora, importação de CSV e de DANFE |
| `internal/danfe` | Texto do PDF (PDFium/WASM) e parser da DANFE |
| `internal/planilha` | Importação de planilhas (antiga ou parecida) e exportação .xlsx |
| `internal/web` | HTTP, sessão, CSRF, SSE, painel e dashboard |
| `web/` | Templates, `app.js`, htmx, fontes e o CSS gerado |
| `assets/app.css` | Entrada do Tailwind (`make css` gera `web/static/css/app.css`) |
| `deploy/` | Fly.io (`fly/`, `FLY.md`); VPS: systemd, Caddy (HTTPS), variáveis de ambiente, Litestream |
| `fly.toml`, `Dockerfile` | App e imagem do Fly.io |

## Testes

```bash
make test                # go vet + go test ./...
```

O parser de DANFE foi validado com PDFs sintéticos. Antes de entrar em
produção, rode-o contra DANFEs reais e a migração contra a planilha de
produção (pasta `amostras/`, fora do git).
