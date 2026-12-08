# AGENTS.md

Guia para agentes de IA (e pessoas) que trabalham neste repositório. Descreve a
arquitetura, as convenções e as regras obrigatórias do projeto.

## Visão geral

**StackOps** é um gerenciador de stacks Docker Compose com deploy em produção via
Traefik. É uma aplicação **all-in-one** escrita em **Go**: a API REST e a interface
web são servidas pelo mesmo binário, e o estado é persistido em um arquivo **YAML**.

## Regras obrigatórias

Estas regras não são negociáveis — qualquer contribuição deve respeitá-las.

### 1. Código modularizado

Cada responsabilidade vive em seu próprio pacote, com dependências explícitas e
sem acoplamento desnecessário. A estrutura atual é:

| Pacote | Responsabilidade |
|---|---|
| `internal/config` | Configuração via variáveis de ambiente |
| `internal/store` | Persistência em YAML (stacks, tokens, usuários) |
| `internal/auth` | Autenticação: senhas (bcrypt), JWT e tokens de API |
| `internal/stack` | Ciclo de vida das stacks (compose, up/down/pull, logs) |
| `internal/docker` | Consulta ao daemon Docker (containers, stats, logs) |
| `internal/registry` | Login/logout em registries privados via `DOCKER_CONFIG` no volume `/data` |
| `internal/api` | Handlers HTTP da API REST |
| `internal/requestlog` | Logs HTTP estruturados da API com redação de dados sensíveis (ignora SPA e assets) |
| `internal/web` | Servidor da interface web embutida |
| `internal/version` | Versão/commit injetados em tempo de build |

Ao adicionar uma feature, crie um pacote novo em vez de inflar um existente.

### 2. Testes automatizados

Toda funcionalidade nova ou correção de bug deve vir acompanhada de testes
automatizados (`*_test.go`), cobrindo o caminho feliz e os casos de erro.

```bash
go test ./... -count=1   # suíte completa
go vet ./...             # análise estática
```

### 3. Banco de dados baseado em YAML

A persistência é um arquivo YAML (`data/db.yaml`), não um banco relacional.
Escritas devem ser atômicas (arquivo temporário + `rename`) e protegidas por
mutex, como em `internal/store`.

### 4. Últimas versões estáveis de Traefik e Go

- **Go**: versão declarada em `go.mod` (atualmente `1.24`).
- **Traefik**: imagem fixada em `docker-compose.yml` (atualmente `v3.8.0`).

Mantenha ambas atualizadas para as versões estáveis mais recentes.

### 5. Go all-in-one (back e front juntos)

O frontend é HTML/CSS/JS puro embutido no binário via `//go:embed`
(`web/static`). Não introduza um servidor de frontend separado, bundlers ou
dependências de build para o front — o deploy é um único container.

## Convenções de código

- **Idioma**: comentários e mensagens de erro em português; identificadores em inglês.
- **Comentários**: apenas onde o código não é autoexplicativo (o "porquê", não o "o quê").
- **Erros**: sempre envolva com contexto (`fmt.Errorf("...: %w", err)`).
- **Segurança**: valide toda entrada que chega do usuário (nomes de stack, IDs de
  container) antes de usá-la em comandos ou caminhos de arquivo.
- **Formatação**: rode `gofmt -w .` antes de finalizar qualquer alteração.

## Fluxo de trabalho

```bash
gofmt -w .               # formata
go vet ./...             # análise estática
go test ./... -count=1   # testes
go build ./...           # compilação
```

O CI (`.github/workflows/deploy.yml`) roda `go vet` e `go test` em todo push e
pull request, e publica a imagem no GHCR em pushes e tags de versão.

## Não apague dados de teste de ./data