package main

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/imdake/ssh2/internal/askpass"
	"github.com/imdake/ssh2/internal/cli"
	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/settings"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
	"github.com/imdake/ssh2/internal/ui"
)

//go:embed theme.toml themes/*.toml plugins
var assets embed.FS

// version is set at build time: -ldflags "-X main.version=0.1.0"
var version = ""

// buildVersion falls back to the module version that "go install" records.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}

// main also serves as the askpass helper: ssh starts it under another name.
func main() {
	paths, err := store.DefaultPaths()
	if err != nil {
		fail(err)
	}
	st := &store.Store{Paths: paths}
	secrets := secret.System()
	conf, confErr := settings.Load(paths)
	i18n.Chinese = i18n.Detect(conf.Language)
	if filepath.Base(os.Args[0]) == askpass.Name && len(os.Args) > 1 {
		os.Exit(askpass.Main(os.Args[1], st, secrets))
	}
	if confErr != nil {
		fail(confErr)
	}
	app := &cli.App{
		Client:   &sshx.Client{Store: st, Secrets: secrets},
		Settings: conf,
		Assets:   assets,
		Version:  buildVersion(),
		TUI:      ui.Run,
	}
	os.Exit(app.Main(os.Args[1:]))
}

// fail reports an error from before the commands are ready.
func fail(err error) {
	fmt.Fprintln(os.Stderr, "ssh2:", err)
	os.Exit(1)
}
