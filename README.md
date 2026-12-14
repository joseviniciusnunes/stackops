# StackOps

Gerenciador de stacks Docker Compose com deploy em produção via Traefik. Aplicação **all-in-one** em Go: API REST + interface web embutidas no mesmo binário, com banco de dados em arquivo **YAML**.

## Funcionalidades

- 📦 **Stacks**: crie e edite stacks Docker Compose em um editor YAML estilo VS Code (CodeMirror). **Salvar** grava e valida sem executar; **Apply** grava, valida (`docker compose config`) e sobe a stack (`docker compose up -d`). O editor também exibe o caminho interno do diretório da stack.
- 🔑 **Tokens sem expiração**: gere tokens por stack para deploy remoto (pull + up) via header `x-api-key`. A rota `/api/deploy` é pública e protegida **exclusivamente** pelo token, que já identifica a stack — ideal para CI/CD.
- 🛡️ **Allow list de IPs por path**: configure regras `allow`/`deny` ordenadas em **Configurações**. A primeira regra que corresponder ao IP e path vence; paths com regras negam IPs não listados e paths sem regras continuam liberados. Use `*` no final do path para aplicar por prefixo (ex.: `/api/deploy*`); sem `*`, a correspondência é exata. Suporta IPs e CIDRs IPv4/IPv6.
- 🔒 **Login na própria aplicação**: sessões **JWT** (stateless, sobrevivem a reinícios do container) com cookie HttpOnly e senhas com bcrypt. No primeiro acesso, um token de configuração é exibido no terminal; cole-o na interface e cadastre a senha do usuário `admin`. O segredo JWT é configurado via variável `JWT_SECRET`.
- ⏱ **Cron**: comandos de terminal agendados por expressão cron de 5 campos, com **timeout obrigatório por job** (em segundos, padrão `60`). Ao estourar o timeout, o comando e seus processos filhos são encerrados. O histórico das **30 últimas execuções** de cada job é persistido em disco (`data/runs/<job-id>/`), sobrevivendo a reinícios do container.
- 🌐 **TLS automático**: domínio com certificado Let's Encrypt via Traefik.
- 🧾 **Logs HTTP estruturados**: cada request gera uma linha JSON com headers, rota, body estruturado, status e duração. Senhas, tokens, cookies e headers de autenticação são redigidos; bodies de streaming são resumidos. Consulte com `docker compose logs stackops`.
- 📋 **Logs limitados**: `json-file` com `max-size: 10m` / `max-file: 3` em todos os serviços para não encher o disco.
- 🗄 **Registries privados**: cadastre host, usuário e token (ex.: GHCR) na tela **Registries**. O StackOps executa o `docker login` com o `DOCKER_CONFIG` no volume `/data`, então o pull das stacks usa essas credenciais mesmo que o `docker login` do host não esteja acessível dentro do container.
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

A versão e o commit são injetados no binário e exibidos apenas na tela de configuração.

## Subindo em produção

```bash
cp .env.example .env   # configure DOMAIN, ACME_EMAIL e JWT_SECRET
docker network create traefik-proxy 2>/dev/null || true
docker compose up -d
```

Acesse `https://$DOMAIN` e entre com `admin` / `admin` (troque a senha em **Configurações**).

Para filtrar o IP de origem quando o StackOps está atrás do Traefik, configure
`TRUSTED_PROXIES` com o CIDR da rede Docker usada pelo proxy (ou IPs/CIDRs
separados por vírgula). O cabeçalho `X-Forwarded-For` só é considerado quando a
conexão chega de um proxy confiável; sem essa configuração, é usado o endereço
direto da conexão.

### Permissões de `./data` e do socket Docker

Não é preciso configurar UID/GID na mão. O container inicia como root apenas
para **detectar em tempo de execução** o dono de `/data` e o grupo do
`/var/run/docker.sock`, ajusta o usuário da aplicação e então **descarta os
privilégios** antes de subir o servidor (ver `internal/entrypoint`).

Isso resolve o caso mais comum de `permission denied` no socket: o GID do grupo
`docker` varia por distribuição (Amazon Linux 2023 usa `995`, Debian/Ubuntu usam
`998`/`999`), então fixá-lo no `.env` quebra em hosts diferentes.

- **`./data`** — se a pasta pertencer ao root (criada automaticamente ou volume
  anônimo), a posse é transferida para o usuário da aplicação. Se pertencer a
  outro UID/GID, o usuário do container assume esses valores.
- **`/var/run/docker.sock`** — o usuário da aplicação é adicionado ao grupo dono
  do socket, criando o grupo no container quando necessário.

Para conferir o resultado:

```bash
docker compose exec stackops id
docker compose exec stackops docker ps
```

## Registries privados

O StackOps roda o `docker compose` **dentro do próprio container**, com o socket
do Docker do host. Credenciais de `docker login` feitas no host ficam em
`~/.docker/config.json` e **não** chegam ao container — por isso um `pull` que
funciona na EC2 pode falhar com `unauthorized` quando disparado pelo StackOps.

Cadastre o registry em **Registries** na interface:

1. Informe o host (`ghcr.io`, `registry.gitlab.com`, `registry.local:5000`), o
   usuário e o token com permissão de leitura de pacotes (`read:packages` no GHCR).
2. O StackOps executa `docker login` e só persiste o registro se o login tiver sucesso.
3. A senha/token é enviada por stdin e fica apenas em
   `/data/docker-config/config.json` (volume persistido, permissão restrita);
   o banco YAML guarda somente host e usuário.
4. Nos próximos `pull`/`up`/deploy a credencial é usada automaticamente.

Para trocar o token, basta cadastrar o mesmo host novamente. Remover o registry
no painel também faz `docker logout`, desautenticando os pulls.

## Atualização remota de uma stack (CI/CD)

```bash
curl --fail-with-body -X POST -H "x-api-key: SEU_TOKEN" https://$DOMAIN/api/deploy
```

O token é gerado na tela **Tokens** da interface, não expira, e é armazenado apenas como hash SHA-256.

A resposta traz o output do terminal do deploy e **só é enviada ao final da
operação**. Quando o comando falha, o status HTTP é `500` e o corpo contém o
erro — use `curl --fail-with-body` para que o pipeline (ex.: GitHub Actions)
falhe junto:

```
$ stackops update app
$ docker compose -p app -f /data/stacks/app/docker-compose.yml pull
Error response from daemon: denied
erro: command finished with exit code 18
```

Para acompanhar o progresso em tempo real, use `?stream=1`. Nesse modo o status
é sempre `200` (o cabeçalho é enviado antes do término) e a falha aparece na
última linha do stream (`erro: ...`):

```bash
curl -sN -X POST -H "x-api-key: SEU_TOKEN" "https://$DOMAIN/api/deploy?stream=1"
```

Exemplo de step no GitHub Actions:

```yaml
- name: Deploy
  run: |
    curl --fail-with-body -sS -X POST \
      -H "x-api-key: ${{ secrets.STACKOPS_TOKEN }}" \
      https://stackops.seudominio.com.br/api/deploy
```

## Desenvolvimento local

### Opção 1 — direto com Go (mais rápido)

```bash
go test ./...
go build -o stackops ./cmd/server
JWT_SECRET=segredo-local-de-teste-com-32-chars DATA_DIR=./data ./stackops   # http://localhost:8080
```

Ou use o script, que carrega o `.env` e sobe com `go run`:

```bash
./run.sh          # http://localhost:8080
./run.sh 8090     # em outra porta
```

O script exige `JWT_SECRET` (mín. 32 caracteres) no `.env` ou no ambiente.

Na primeira inicialização sem usuário cadastrado, copie o token de configuração
impresso no terminal e cole-o na tela de acesso do StackOps. Em seguida, defina
a senha da conta `admin`; não existe senha padrão.
Variáveis passadas na linha de comando têm precedência sobre o `.env`.

> **Acesso ao socket do Docker (rodando direto no host):** o app usa o `docker`
> CLI, então o seu usuário precisa estar no grupo `docker`:
>
> ```bash
> sudo usermod -aG docker "$USER"   # depois faça logout/login (ou `newgrp docker`)
> ```
>
> Sem isso, a aba **Containers** mostra
> `permission denied while trying to connect to the Docker daemon socket`.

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
  store/           banco de dados YAML (stacks, tokens, users, jobs, registries)
  auth/            geração/validação de tokens (SHA-256, comparação em tempo constante)
  stack/           ciclo de vida das stacks (compose, up/down/pull, streaming de logs)
  api/             API REST
  requestlog/      logs HTTP JSON da API com redação de dados sensíveis
  web/             handler da interface web
  entrypoint/      ajuste de UID/GID e descarte de privilégios no boot
  cron/            agendamento e execução de comandos
  runlog/          histórico de execuções em disco (um diretório por job)
web/static/        SPA embutida (editor YAML, terminal, tokens)
docker-compose.yml Traefik v3 + aplicação (ghcr.io/joseviniciusnunes/stackops:latest)
.github/workflows/ pipeline de testes e publicação da imagem no GHCR
```
