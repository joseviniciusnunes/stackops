# StackOps

Gerenciador de stacks Docker Compose com deploy em produção via Traefik. Aplicação **all-in-one** em Go: API REST + interface web embutidas no mesmo binário, com banco de dados em arquivo **YAML**.

## Funcionalidades

- 📦 **Stacks**: crie e edite stacks Docker Compose em um editor YAML estilo VS Code (CodeMirror), com botão **Apply** que grava, valida (`docker compose config`) e sobe a stack (`docker compose up -d`), exibindo o terminal com os logs do comando em tempo real.
- 🔑 **Tokens sem expiração**: gere tokens por stack para deploy remoto (pull + up) via header `x-api-key`. A rota `/api/deploy` é pública e protegida **exclusivamente** pelo token, que já identifica a stack — ideal para CI/CD.
- 🔒 **Login na própria aplicação**: sessões **JWT** (stateless, sobrevivem a reinícios do container) com cookie HttpOnly, senhas com bcrypt. Usuário padrão na primeira execução: `admin` / `admin` (troque em **Configurações**). O segredo é configurado via variável `JWT_SECRET`.
- 🌐 **TLS automático**: domínio com certificado Let's Encrypt via Traefik.
- 📋 **Logs limitados**: `json-file` com `max-size: 10m` / `max-file: 3` em todos os serviços para não encher o disco.
- 🗂 **Menu lateral** preparado para novas features.

## Build e publicação da imagem (GitHub Actions)

O workflow [.github/workflows/deploy.yml](.github/workflows/deploy.yml) roda testes e publica a imagem no GHCR:

- **Push em `master`/`main`** → publica `ghcr.io/joseviniciusnunes/stackops:sha-<curto>`
- **Tag `v*.*.*`** (ex.: `v1.2.3`) → publica `1.2.3`, `1.2`, `1`, `latest` e `sha-<curto>`
- **Pull request** → apenas roda os testes (não publica)

Para lançar uma versão:

```bash
git tag v1.0.0
git push origin v1.0.0
```

A versão e o commit são injetados no binário (visíveis em `GET /api/version`).

## Subindo em produção

```bash
cp .env.example .env   # configure DOMAIN, ACME_EMAIL, JWT_SECRET, DOCKER_GID e PUID/PGID
docker network create traefik-proxy 2>/dev/null || true
docker compose up -d
```

Acesse `https://$DOMAIN` e entre com `admin` / `admin` (troque a senha em **Configurações**).

### Permissões das pastas `./data` e do socket Docker

O container roda com o UID/GID definidos em `PUID`/`PGID` (padrão `1000:1000`) e
precisa de dois acessos no host:

- **`./data`** — o dono da pasta deve ser `PUID:PGID`. Descubra com
  `stat -c '%u:%g' ./data` e ajuste no `.env`. Se a pasta não existir, crie antes
  de subir (`mkdir -p data`) para não ser criada como `root`.
- **`/var/run/docker.sock`** — o `DOCKER_GID` deve bater com o grupo do socket
  (`stat -c '%g' /var/run/docker.sock`).

Se o app não conseguir gravar em `./data`, ele encerra no boot com uma mensagem
indicando o ajuste de `PUID`/`PGID`.

## Atualização remota de uma stack (CI/CD)

```bash
curl -X POST -H "x-api-key: SEU_TOKEN" https://$DOMAIN/api/deploy
```

O token é gerado na tela **Tokens** da interface, não expira, e é armazenado apenas como hash SHA-256.

A resposta é um **stream NDJSON** (um JSON por linha) com o terminal do deploy em tempo real — ideal para GitHub Actions. A última linha tem `done: true` com o resultado:

```
{"time":"...","stream":"system","line":"$ docker compose -p app ... pull"}
{"time":"...","stream":"stderr","line":" Image nginx:alpine Pulled "}
{"done":true,"op":"update","exit_code":0,"success":true}
```

Exemplo de step no GitHub Actions (falha o job se o deploy falhar):

```yaml
- name: Deploy
  run: |
    curl -sN -X POST -H "x-api-key: ${{ secrets.STACKOPS_TOKEN }}" \
      https://stackops.seudominio.com.br/api/deploy | \
    while IFS= read -r line; do
      echo "$line" | jq -r 'if .done then empty else .line end'
      done=$(echo "$line" | jq -r '.done // false')
      if [ "$done" = "true" ]; then
        echo "$line" | jq -e '.success' > /dev/null || exit 1
      fi
    done
```

## Desenvolvimento local

### Opção 1 — direto com Go (mais rápido)

```bash
go test ./...
go build -o stackops ./cmd/server
JWT_SECRET=segredo-local-de-teste-com-32-chars DATA_DIR=./data ./stackops   # http://localhost:8080
```

### Opção 2 — Docker, modo local (sem Traefik/TLS/basic auth)

No `.env`, ative a variável:

```bash
COMPOSE_FILE=docker-compose.yml:docker-compose.local.yml
```

Depois suba normalmente:

```bash
docker compose up -d --build   # http://localhost:8080
```

Sem `.env`, também funciona passando os arquivos explicitamente:

```bash
docker compose -f docker-compose.yml -f docker-compose.local.yml up -d --build
```

## Estrutura

```
cmd/server/        ponto de entrada
internal/
  config/          configuração via variáveis de ambiente
  store/           banco de dados YAML (stacks + tokens)
  auth/            geração/validação de tokens (SHA-256, comparação em tempo constante)
  stack/           ciclo de vida das stacks (compose, up/down/pull, streaming de logs)
  api/             API REST
  web/             handler da interface web
web/static/        SPA embutida (editor YAML, terminal, tokens)
docker-compose.yml Traefik v3 + aplicação (ghcr.io/joseviniciusnunes/stackops:latest)
.github/workflows/ pipeline de testes e publicação da imagem no GHCR
```
