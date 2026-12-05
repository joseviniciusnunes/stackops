// Package entrypoint prepara o ambiente do container antes de iniciar o
// servidor: alinha o UID/GID do usuário da aplicação com o dono de /data e com
// o grupo do socket do Docker, e então executa o binário como esse usuário.
//
// Isso elimina a necessidade de acertar PUID/PGID/DOCKER_GID na mão: o GID do
// socket varia por distribuição (Amazon Linux 2023 usa 995, Debian/Ubuntu usam
// 998/999), então detectamos os valores reais em tempo de execução.
package entrypoint

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Config reúne os caminhos e nomes usados na preparação.
type Config struct {
	// User é o nome do usuário da aplicação (ex.: "stackops").
	User string
	// DataDir é o diretório de dados montado do host (ex.: "/data").
	DataDir string
	// SocketPath é o socket do Docker (ex.: "/var/run/docker.sock").
	SocketPath string
	// Binary é o executável a ser iniciado após a preparação.
	Binary string
	// Args são os argumentos repassados ao executável.
	Args []string
}

// Default devolve a configuração padrão do container.
func Default() Config {
	return Config{
		User:       "stackops",
		DataDir:    "/data",
		SocketPath: "/var/run/docker.sock",
		Binary:     "/app/stackops",
	}
}

// Run prepara o ambiente e executa o binário. Deve ser chamado como PID 1.
func Run(cfg Config) error {
	if os.Geteuid() != 0 {
		// Já estamos sem privilégios (ex.: `docker run --user`): nada a ajustar.
		return execBinary(cfg.Binary, cfg.Args, nil, "")
	}

	u, err := user.Lookup(cfg.User)
	if err != nil {
		return fmt.Errorf("usuário %q não encontrado: %w", cfg.User, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return fmt.Errorf("uid inválido para %q: %w", cfg.User, err)
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return fmt.Errorf("gid inválido para %q: %w", cfg.User, err)
	}

	// 1) alinha o dono do usuário com o dono de /data, para poder gravar nele
	if st, err := os.Stat(cfg.DataDir); err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("inspecionando %s: %w", cfg.DataDir, err)
		}
		// diretório ainda não existe: cria já com o dono correto
		if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
			return fmt.Errorf("criando %s: %w", cfg.DataDir, err)
		}
		if err := chownTree(cfg.DataDir, uid, gid); err != nil {
			return fmt.Errorf("transferindo posse de %s: %w", cfg.DataDir, err)
		}
	} else if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		dataUID, dataGID := int(sys.Uid), int(sys.Gid)
		switch {
		case dataUID == 0 || dataGID == 0:
			// /data pertence ao root (volume anônimo ou pasta criada como
			// root): transfere a posse para o usuário da aplicação em vez
			// de rodar como root
			if err := chownTree(cfg.DataDir, uid, gid); err != nil {
				return fmt.Errorf("transferindo posse de %s: %w", cfg.DataDir, err)
			}
		default:
			if dataUID != uid {
				if err := usermod("-o", "-u", strconv.Itoa(dataUID), cfg.User); err != nil {
					return fmt.Errorf("ajustando uid para %d: %w", dataUID, err)
				}
				uid = dataUID
			}
			if dataGID != gid {
				name, err := ensureGroup(dataGID)
				if err != nil {
					return err
				}
				if err := usermod("-g", name, cfg.User); err != nil {
					return fmt.Errorf("ajustando gid para %d: %w", dataGID, err)
				}
				gid = dataGID
			}
		}
	}

	// 2) garante acesso ao socket do docker adicionando o usuário ao grupo dono
	if st, err := os.Stat(cfg.SocketPath); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			socketGID := int(sys.Gid)
			if socketGID != gid {
				name, err := ensureGroup(socketGID)
				if err != nil {
					return err
				}
				if err := usermod("-a", "-G", name, cfg.User); err != nil {
					return fmt.Errorf("adicionando %q ao grupo %q: %w", cfg.User, name, err)
				}
			}
		}
	}

	// relê o usuário para pegar os grupos já atualizados pelos usermod acima
	groups, err := groupIDs(cfg.User, gid)
	if err != nil {
		return err
	}
	return execBinary(cfg.Binary, cfg.Args, &syscall.Credential{
		Uid:    uint32(uid),
		Gid:    uint32(gid),
		Groups: groups,
	}, u.HomeDir)
}

// chownTree transfere recursivamente a posse de dir para uid:gid.
func chownTree(dir string, uid, gid int) error {
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chown(path, uid, gid)
	})
}

// ensureGroup devolve o nome do grupo com o GID informado, criando-o quando
// ainda não existir no container (o GID do host pode não ter correspondente).
func ensureGroup(gid int) (string, error) {
	if g, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil {
		return g.Name, nil
	}
	name := "g" + strconv.Itoa(gid)
	if err := addgroup("-g", strconv.Itoa(gid), "-S", name); err != nil {
		return "", fmt.Errorf("criando grupo %s (gid %d): %w", name, gid, err)
	}
	return name, nil
}

// groupIDs devolve os GIDs de todos os grupos do usuário (incluindo o primário),
// para que o processo mantenha o acesso ao socket do docker após o exec.
func groupIDs(name string, primaryGID int) ([]uint32, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return nil, fmt.Errorf("relendo usuário %q: %w", name, err)
	}
	ids, err := u.GroupIds()
	if err != nil {
		return nil, fmt.Errorf("lendo grupos de %q: %w", name, err)
	}
	set := map[uint32]struct{}{uint32(primaryGID): {}}
	for _, id := range ids {
		n, err := strconv.Atoi(id)
		if err != nil {
			continue
		}
		set[uint32(n)] = struct{}{}
	}
	out := make([]uint32, 0, len(set))
	for g := range set {
		out = append(out, g)
	}
	return out, nil
}

// execProcess permite substituir o exec do processo nos testes.
var execProcess = syscall.Exec

// setgroups/setgid/setuid são variáveis para permitir testes.
var (
	setgroups = syscall.Setgroups
	setgid    = syscall.Setgid
	setuid    = syscall.Setuid
)

// execBinary substitui o processo atual pelo binário da aplicação. Com cred
// nil, herda o usuário/grupos atuais; caso contrário, descarta privilégios para
// o UID/GID e grupos informados antes do exec.
func execBinary(binary string, args []string, cred *syscall.Credential, home string) error {
	if cred != nil {
		if err := dropPrivileges(cred); err != nil {
			return err
		}
	}
	argv := append([]string{binary}, args...)
	env := os.Environ()
	if home != "" {
		found := false
		for i, variable := range env {
			if strings.HasPrefix(variable, "HOME=") {
				env[i] = "HOME=" + home
				found = true
				break
			}
		}
		if !found {
			env = append(env, "HOME="+home)
		}
	}
	if err := execProcess(binary, argv, env); err != nil {
		return fmt.Errorf("executando %s: %w", binary, err)
	}
	return nil
}

// dropPrivileges assume o UID/GID alvo. A ordem importa: os grupos
// suplementares e o GID precisam ser definidos antes do UID, pois após
// setuid o processo perde a capacidade de alterá-los.
func dropPrivileges(cred *syscall.Credential) error {
	groups := make([]int, len(cred.Groups))
	for i, g := range cred.Groups {
		groups[i] = int(g)
	}
	if err := setgroups(groups); err != nil {
		return fmt.Errorf("definindo grupos suplementares: %w", err)
	}
	if err := setgid(int(cred.Gid)); err != nil {
		return fmt.Errorf("definindo gid %d: %w", cred.Gid, err)
	}
	if err := setuid(int(cred.Uid)); err != nil {
		return fmt.Errorf("definindo uid %d: %w", cred.Uid, err)
	}
	return nil
}

func usermod(args ...string) error {
	return run("usermod", args...)
}

func addgroup(args ...string) error {
	return run("addgroup", args...)
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
