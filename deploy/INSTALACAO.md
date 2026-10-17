# Instalação na VPS (Ubuntu/Debian)

Um executável único, sem dependências: o banco (SQLite), os templates, o CSS,
o htmx, as fontes e o leitor de PDF (PDFium em WebAssembly) vão dentro dele.

## 1. Gerar o binário (na sua máquina)

```bash
make dist          # Linux amd64 e arm64 em dist/
```

No Windows: `./build.ps1 dist`. Use `dist/aslam-linux-arm64` em VMs ARM
(Oracle Cloud Free Tier) e `dist/aslam-linux-amd64` nas demais.

## 2. Preparar o servidor

```bash
sudo useradd --system --home /var/lib/aslam --shell /usr/sbin/nologin aslam
sudo mkdir -p /opt/aslam /etc/aslam /var/lib/aslam/backups
sudo chown -R aslam:aslam /var/lib/aslam
sudo chmod 750 /var/lib/aslam

# envie o binário (scp) e instale
sudo install -m 755 aslam-linux-amd64 /opt/aslam/aslam
sudo install -m 640 -g aslam deploy/aslam.env.example /etc/aslam/aslam.env
sudo install -m 644 deploy/aslam.service /etc/systemd/system/aslam.service
```

## 3. Criar o administrador

```bash
sudo -u aslam env $(grep -v '^#' /etc/aslam/aslam.env | xargs) /opt/aslam/aslam usuario criar -login admin -nome "Administrador" -perfil admin
```

A senha é pedida no terminal (mínimo de 8 caracteres). Os demais usuários
são criados pela tela **Administração → Usuários**.

## 4. Subir o serviço e o HTTPS

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now aslam
sudo systemctl status aslam

sudo apt install -y caddy
sudo cp deploy/Caddyfile /etc/caddy/Caddyfile   # troque o domínio
sudo systemctl reload caddy
```

O DNS do domínio precisa apontar para o IP da VPS antes do `reload` (o Caddy
emite o certificado na hora). Libere só as portas 80 e 443 no firewall;
a 8080 fica restrita ao loopback.

## 5. Migrar a planilha antiga

Pela tela **Administração → Migração da planilha** (rode primeiro como
simulação e confira os cards de cada mês com o painel antigo), ou pelo
terminal:

```bash
sudo -u aslam env $(grep -v '^#' /etc/aslam/aslam.env | xargs) \
  /opt/aslam/aslam importar-planilha -arquivo Aslam.xlsx -ano 2026 -simular
```

Tire o `-simular` para gravar. Uma pasta de trabalho por ano.

## Backups

- Diário, às 02:00, em `/var/lib/aslam/backups` (14 cópias).
- Sob demanda: **Administração → Backup** baixa uma cópia consistente.
- Contínuo (opcional): `deploy/litestream.yml` replica para um bucket
  S3-compatível gratuito (Cloudflare R2, Backblaze B2).

Para restaurar: pare o serviço, copie o backup para `/var/lib/aslam/aslam.db`
(dono `aslam`) e suba de novo.

## Atualizar

```bash
sudo install -m 755 aslam-linux-amd64 /opt/aslam/aslam
sudo systemctl restart aslam
```

As migrações do banco rodam sozinhas na subida.
