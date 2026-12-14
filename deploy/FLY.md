# Deploy no Fly.io

Uma máquina em São Paulo (`gru`) com um volume de 1 GB para o SQLite.
O Litestream copia cada gravação para um bucket do Tigris (o armazenamento
de objetos do Fly) em segundos. A máquina desliga quando ninguém está com o
site aberto e religa no primeiro acesso.

| Peça | Onde fica |
|---|---|
| Configuração do app | [`fly.toml`](../fly.toml) |
| Imagem (Aslam + Litestream) | [`Dockerfile`](../Dockerfile) |
| Inicialização, réplica e atalho de administração | [`deploy/fly/`](fly/) |

> **Nunca rode mais de uma máquina.** O SQLite tem um só escritor, e cada
> máquina teria o próprio disco. Use sempre `fly deploy --ha=false`.

## Primeira vez

Instale o [flyctl](https://fly.io/docs/flyctl/install/) e entre na conta:

```bash
fly auth login
```

Crie o app, o volume e o bucket. O `fly storage create` grava as chaves do
bucket como secrets do app (`BUCKET_NAME`, `AWS_*`):

```bash
fly apps create aslam
fly volumes create aslam_dados --app aslam --region gru --size 1 --yes
fly storage create --app aslam --name aslam-litestream --yes
```

Publique:

```bash
fly deploy --ha=false
```

Crie o administrador. A senha é pedida no terminal:

```bash
fly ssh console --pty -C "aslam usuario criar -login admin -nome Administrador -perfil admin"
```

O site fica em https://aslam.fly.dev. Os demais usuários são criados em
**Administração → Usuários**, e a planilha antiga é migrada em
**Administração → Importar planilha** (rode primeiro como simulação).

## Atualizar

```bash
fly deploy --ha=false
```

As migrações do banco rodam sozinhas na subida.

### A imagem

Cada deploy monta a imagem inteira a partir do [`Dockerfile`](../Dockerfile):
Alpine 3.22 do dia com `apk upgrade` (atualizações de segurança do sistema,
dos certificados e do OpenSSL), o Aslam e o Litestream compilados com o Go
do build. Não monte a imagem nova sobre a anterior (`FROM
registry.fly.io/aslam:...`): os pacotes do sistema param no tempo e cada
deploy soma camadas, até o Docker recusar (cerca de 127). Foi o que
aconteceu até 01/12/2026: 117 camadas, 1,6 GB e o Alpine de setembro; a
imagem montada inteira tem cerca de 100 MB.

Para conferir a imagem publicada:

```bash
fly ssh console -C "cat /etc/alpine-release"   # versão do Alpine
fly ssh console -C "litestream version"
```

Sem deploy por mais de um mês, publique de novo a mesma versão (`fly
deploy --ha=false`) para a imagem receber as atualizações do Alpine. O
Alpine 3.22 tem correções de segurança até maio de 2027; antes disso, troque
para a versão estável seguinte no `Dockerfile`.

O Litestream (`LITESTREAM_VERSION` no Dockerfile) é compilado do código
publicado no proxy de módulos do Go. Ao trocar de versão, confira que a
réplica existente continua: a 0.5.18 continuou a réplica da 0.5.17, e a
0.5.17 restaura o que a 0.5.18 gravou (teste de 02/12/2026).

## Acompanhar

```bash
fly status
fly logs
```

Na subida, o log mostra `Aslam ouvindo em :8080` e, quando a réplica está
ligada, as mensagens do Litestream. Se aparecer `BUCKET_NAME não definido`,
o banco não está sendo copiado: rode o `fly storage create` acima e
publique de novo.

## Backups

- **Litestream (contínuo):** cada gravação vai para o Tigris em segundos,
  com snapshot diário guardado por 7 dias.
- **Snapshots do volume:** o Fly tira um por dia, guardado por 14 dias
  (`fly volumes snapshots list <id do volume>`).
- **Cópia no próprio volume:** às 02:00, quando a máquina está ligada,
  guardando 7 dias em `/data/backups`.
- **Sob demanda:** **Administração → Backup** baixa uma cópia consistente.

## Restaurar

Se o volume se perder, crie outro com o mesmo nome e publique de novo: na
subida, o Litestream vê o volume vazio e restaura o banco do Tigris sozinho.

```bash
fly volumes create aslam_dados --app aslam --region gru --size 1 --yes
fly deploy --ha=false
```

Para voltar o banco a um momento anterior (por exemplo, antes de uma
importação errada):

```bash
fly ssh console
```

```bash
litestream restore -config /etc/litestream.yml -timestamp 2026-10-17T14:00:00Z -o /data/restaurado.db /data/aslam.db
```

Confira o arquivo restaurado e troque pelo atual com o app parado. Na
dúvida, baixe antes um backup pela tela de administração.

O WMS de Expedição (/wms) tem banco próprio, `/data/wms.db`, com réplica
separada no mesmo bucket (caminho `wms.db`). Para restaurá-lo, troque os
caminhos no comando acima (`-o /data/wms-restaurado.db /data/wms.db`).
Backup manual: `fly ssh console -C "aslam wms backup -destino /data/backups/wms-manual.db"`.

O Controle de Escoltas (/escoltas) também tem banco próprio, `/data/escoltas.db`,
com réplica no mesmo bucket (caminho `escoltas.db`) e backup diário
(`escoltas-AAAAMMDD-HHMMSS.db`). Backup manual:
`fly ssh console -C "aslam escoltas backup -destino /data/backups/escoltas-manual.db"`.
Importação da planilha (só com o banco vazio, ou com `-substituir`): envie o
arquivo para `/data` e rode `aslam escoltas importar-planilha -arquivo /data/X.xlsx -simular`
e, conferido o relatório, sem `-simular`.

O cadastro de clientes (Administração → Clientes) tem banco próprio,
`/data/clientes.db`, com réplica no mesmo bucket (caminho `clientes.db`) e
backup diário (`clientes-AAAAMMDD-HHMMSS.db`). Backup manual:
`fly ssh console -C "aslam clientes backup -destino /data/backups/clientes-manual.db"`.

O Orçamento de Logística MI (/orcamento) tem banco próprio,
`/data/orcamento.db`, com réplica no mesmo bucket (caminho `orcamento.db`) e
backup diário (`orcamento-AAAAMMDD-HHMMSS.db`). Backup manual:
`fly ssh console -C "aslam orcamento backup -destino /data/backups/orcamento-manual.db"`.

O rastreio (km percorrido de cada AE pela OpenTech) tem banco próprio,
`/data/rastreio.db`, com réplica no mesmo bucket (caminho `rastreio.db`) e
backup diário (`rastreio-AAAAMMDD-HHMMSS.db`). Backup manual:
`fly ssh console -C "aslam rastreio backup -destino /data/backups/rastreio-manual.db"`.
A consulta à OpenTech (de 40 em 40 minutos, das 05:00 às 19:00 de Brasília) só roda com as credenciais, que
ficam em secrets (digite os valores você mesmo; nunca vão para o git):
`fly secrets set ASLAM_OPENTECH_USUARIO=... ASLAM_OPENTECH_SENHA=... ASLAM_OPENTECH_DOMINIO=... -a aslam`.
Para testar na homologação antes, acrescente
`ASLAM_OPENTECH_URL=https://wshomologa.opentechgr.com.br/sgropentechhomologacao/sgrOpentech.asmx`.
Consulta na hora: `fly ssh console -C "aslam rastreio consultar"`.

O banco fiscal (peso e autorização de cada NF, CTe, descarga e diferença),
`/data/fiscal.db`, também tem réplica própria (caminho `fiscal.db`) e backup
diário (`fiscal-AAAAMMDD-HHMMSS.db`). Ele é anexado ao `aslam.db` pelo Aslam:
**restaure os dois para o mesmo momento** (mesmo `-timestamp`), trocando os
caminhos no comando acima (`-o /data/fiscal-restaurado.db /data/fiscal.db`).
Se o `aslam.db` voltar sem o `fiscal.db`, o Aslam não sobe e avisa: restaure o
`fiscal.db`. Só sem backup algum suba uma vez com `ASLAM_FISCAL_RECOPIAR=1`
(recopia os valores antigos, congelados na tabela de viagens). O
`aslam backup -destino X.db` grava também `X-fiscal.db`.

## Domínio próprio

```bash
fly certs add viagens.suaempresa.com.br
```

O comando mostra os registros DNS a criar. O certificado sai sozinho
quando o DNS propagar.

## Custos

- **Máquina:** `shared-cpu-1x` com 768 MB (desde 26/11/2026; antes,
  `shared-cpu-2x` com 1 GB), sempre ligada (`min_machines_running = 1`).
  Parada, ela solta os recursos reservados no servidor do Fly, e religar
  depende de haver capacidade livre ali. Em uso normal o Aslam fica perto de
  110 MB, com a CPU parada; o pico medido com 1 GB foi de 372 MB. O
  `GOMEMLIMIT` (560 MiB) e o swap de 512 MB seguram picos de PDF e planilha;
  se a memória apertar, volte o `memory` do `[[vm]]` para `1gb` (e o
  `GOMEMLIMIT` para `800MiB`). Na região `gru` o preço de CPU e memória é
  1,615× o da tabela do Fly; uma reserva anual (Billing → Reservations, blocos
  de US$ 36/ano = US$ 5/mês de uso em máquinas compartilhadas de `gru`) dá
  40% de desconto.
- **Volume:** 1 GB.
- **Tigris:** os primeiros 5 GB são gratuitos; o que pesa são as requisições
  (US$ 0,005 por mil PUT/LIST, com 10 mil grátis por mês). Até 14/12/2026 o
  Litestream listava o bucket a cada 15 s para cada banco (a faxina dos
  arquivos L0, padrão dele), ~2,4 milhões de LIST por mês com 7 bancos, perto
  de US$ 12, mesmo com o sistema parado. O `l0-retention-check-interval: 10m`
  do `litestream.yml` baixa para ~60 mil (~US$ 0,25). Cada banco novo na
  réplica soma 2 LIST por varredura.

O total fica em poucos dólares por mês (a máquina ligada o mês inteiro é a
maior parte).
