-- Apresentações (tour guiado de cada tela): as que o usuário já viu,
-- separadas por espaço. Vazio para todos: cada um vê cada tela uma vez.
ALTER TABLE usuarios ADD COLUMN apresentacoes TEXT NOT NULL DEFAULT '';
