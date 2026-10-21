# expensao-wms

Palavra-chave para trazer de volta ao WMS de Expedição o que foi escondido em
21/10/2026, a pedido do usuário ("pode ser que elas retornem para o WMS,
futuramente"). Procure por `expensao-wms` no código.

## O que saiu da tela (e continua guardado)

Seis carimbos de horário. Eles continuam no catálogo (`internal/wms/campos.go`),
no banco `wms.db` (tabela `cargas`), na importação da planilha do WMS e no
cálculo de status:

| Coluna | Campo | Rótulo curto | Setor |
|---|---|---|---|
| M | `h_inicio_embarque` | Iníc. emb. | Expedição |
| N | `h_fim_embarque` | Fim emb. | Expedição |
| Q | `h_rastreabilidade` | Rastr. | Qualidade / SIF |
| R | `h_dcpoa` | DCPOA | Qualidade / SIF |
| S | `h_laudo` | Laudo | Qualidade / SIF |
| T | `h_csn` | CSN | Qualidade / SIF |

Junto com eles saíram:

- os cards de status 05 (Em embarque), 06 (Aguardando peso de saída),
  09 (Documentação em andamento) e 10 (Aguardando liberação), que só existem
  com esses carimbos;
- a meta de Embarque no painel da carga (início → fim do embarque);
- a cor "Expedição" da legenda da tabela;
- as colunas desses carimbos na matriz de permissões. As permissões que cada
  grupo tinha neles são preservadas ao gravar a matriz.

## Como trazer de volta

1. `internal/wms/campos.go`: esvazie `HorasOcultas`. A tabela, o painel da
   carga e a matriz voltam a mostrar os seis carimbos.
2. `internal/wms/painel.go`: em `StatusEmAndamento`, devolva 5, 6, 9 e 10
   (a ordem era 2, 3, 4, 5, 6, 7, 8, 9, 10 e agora há também o 12).
3. `web/wms/templates/partials/wms_detalhe.html`: volte o bloco da meta de
   Embarque (ver o comentário `expensao-wms`).
4. `web/wms/templates/partials/wms_corpo.html`: volte "Expedição" à legenda e
   ajuste o `colspan` da linha vazia (+6).
5. Rode `go test ./internal/wms/...` e ajuste `TestIndicadores` e
   `TestTelasEPermissoes`, que hoje conferem que esses itens estão escondidos.
