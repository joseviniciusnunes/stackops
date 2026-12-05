// Package version expõe a versão da aplicação, injetada em tempo de build.
package version

// Version é preenchida via -ldflags "-X .../internal/version.Version=..."
// (vazio em builds locais).
var Version = "dev"

// Commit é o SHA do commit do build, injetado via ldflags.
var Commit = "unknown"
