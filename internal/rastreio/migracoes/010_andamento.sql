-- As AEs em andamento na OpenTech na última consulta que trouxe a lista
-- (sgrRelRelacaoAutorizacaoEmbarqueV2). O Mapa de Entregas mantém nos cards
-- a viagem do mês anterior já entregue enquanto ela não for concluída na
-- OpenTech. Antes da primeira consulta, vazia: o mapa fica como antes (a
-- entregue do mês anterior sai dos cards).
CREATE TABLE andamento (
    ae       TEXT PRIMARY KEY,
    consulta INTEGER NOT NULL
);
