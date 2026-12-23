package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/imdake/ssh2/internal/cli"
	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/settings"
	"github.com/imdake/ssh2/internal/sshx"
	"github.com/imdake/ssh2/internal/store"
)

func newApp(t *testing.T) *cli.App {
	t.Helper()
	t.Setenv("SSH2_HOME", t.TempDir())
	i18n.Chinese = true
	p, err := store.DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	conf, _ := settings.Load(p)
	app := &cli.App{Client: &sshx.Client{Store: &store.Store{Paths: p}, Secrets: secret.Memory{}}, Settings: conf, Assets: os.DirFS("../..")}
	if err := settings.Prepare(p, app.Assets); err != nil {
		t.Fatal(err)
	}
	return app
}

func testModel(t *testing.T) *Model {
	t.Helper()
	app := newApp(t)
	st := app.Client.Store
	if err := st.Install(); err != nil {
		t.Fatal(err)
	}
	err := st.Update(func(db *store.DB) error {
		g := db.EnsureGroup("acme")
		g.User, g.Jump, g.Note = "root", "acme-bastion", "先连 VPN"
		db.EnsureGroup("globex").User = "admin"
		for _, h := range []*store.Host{
			{Name: "acme-web", Group: "acme", Addr: "10.0.0.11", Tags: []string{"prod"}, Auth: store.AuthPassword},
			{Name: "acme-db", Group: "acme", Addr: "10.0.0.12", Tags: []string{"prod", "mysql"}, Auth: store.AuthPassword},
			{Name: "acme-test", Group: "acme", Addr: "10.0.0.21", User: "deploy", Port: 2222, Tags: []string{"test"}},
			{Name: "acme-bastion", Group: "acme", Addr: "203.0.113.8", User: "jump", Auth: store.AuthPassword},
			{Name: "globex-erp", Group: "globex", Addr: "198.51.100.20", Tags: []string{"prod"}, Note: "CentOS 6", Extra: []string{"HostKeyAlgorithms +ssh-rsa"}},
			{Name: "globex-dev", Group: "globex", Addr: "198.51.100.30", Tags: []string{"dev"}},
			{Name: "blog", Addr: "192.0.2.44", User: "root", Tags: []string{"prod"}},
		} {
			if err := db.Add(h); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	app.Client.Secrets.Set("acme-web", "pw")
	m := New(Options{App: app, Dark: true})
	m.status = map[string]sshx.Status{"acme-bastion": {Online: true}, "globex-erp": {Online: false}, "blog": {Online: true}}
	m.saved = map[string]bool{"acme-web": true}
	return m
}

func press(m *Model, keys ...string) {
	special := map[string]tea.KeyType{
		"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown,
		"left": tea.KeyLeft, "right": tea.KeyRight, "ctrl+s": tea.KeyCtrlS,
	}
	for _, k := range keys {
		if t, ok := special[k]; ok {
			m.Update(tea.KeyMsg{Type: t})
			continue
		}
		for _, r := range k {
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
}

func current(m *Model) string {
	r, ok := m.selected()
	if !ok || r.host == nil {
		return ""
	}
	return r.host.Name
}

func load(t *testing.T, m *Model) *store.DB {
	t.Helper()
	db, err := m.app.Client.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// Every screen must fill the window exactly, or the terminal scrolls and tears.
func TestEveryScreenFillsTheWindow(t *testing.T) {
	reports := map[string]*sshx.Report{
		"running": nil,
		"fix": {Host: "globex-erp", Checks: []sshx.Check{{OK: true, Text: "ok"}, {Text: strings.Repeat("很长的说明 ", 20)}},
			Fix: &sshx.Fix{Host: "globex-erp", Options: [][2]string{{"KexAlgorithms", "+" + strings.Repeat("diffie-hellman-group1-sha1,", 5)}}}},
		"changed": {Host: "globex-erp", Advice: []string{"原指纹 x", "新指纹 y"}, Fix: &sshx.Fix{ForgetKey: true}},
	}
	setups := map[string]func(*Model){
		"search": func(m *Model) {}, "list": func(m *Model) { press(m, "tab") }, "empty": func(m *Model) { press(m, "zzzz") },
		"group": func(m *Model) { press(m, "tab", "up") }, "add": func(m *Model) { press(m, "tab", "a", "ctrl+s") },
		"edit": func(m *Model) { press(m, "tab", "e") }, "group-edit": func(m *Model) { press(m, "tab", "up", "e") },
		"delete": func(m *Model) { press(m, "tab", "down", "down", "down", "x") }, "delete-group": func(m *Model) { press(m, "tab", "up", "x") },
		"run": func(m *Model) { press(m, "tab", "r") }, "setup": func(m *Model) { press(m, "tab", "S") },
		"tunnels": func(m *Model) { press(m, "tab", "T") }, "tunnel-add": func(m *Model) { press(m, "tab", "T", "a") },
		"help": func(m *Model) { press(m, "tab", "?") }, "theme": func(m *Model) { press(m, "tab", "t", "down") },
		"plugins": func(m *Model) { press(m, "tab", "p") }, "trust": func(m *Model) { press(m, "tab", "p", "c") },
		"install": func(m *Model) { m.screen = screenInstall }, "no-hosts": func(m *Model) { m.db = &store.DB{}; m.rebuild(nil) },
	}
	for name, r := range reports {
		setups["doctor-"+name] = func(m *Model) { m.screen, m.doctorName, m.doctor = screenDoctor, "globex-erp", r }
	}
	for name, setup := range setups {
		m := testModel(t)
		m.cfg.Columns = []string{"name", "tags", "address", "last", "status"}
		setup(m)
		for _, size := range [][2]int{{140, 40}, {100, 24}, {84, 20}, {60, 16}, {34, 10}} {
			for _, border := range []string{"line", "rounded", "none"} {
				for _, density := range []string{"compact", "comfortable"} {
					for _, zh := range []bool{true, false} {
						i18n.Chinese = zh
						m.cfg.Border, m.cfg.Density = border, density
						m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
						lines := strings.Split(m.View(), "\n")
						id := fmt.Sprintf("%v %s %s zh=%v %s", size, border, density, zh, name)
						if len(lines) != size[1] {
							t.Fatalf("%s: %d lines", id, len(lines))
						}
						for i, l := range lines {
							if w := ansi.StringWidth(l); w != size[0] {
								t.Fatalf("%s: line %d is %d wide: %q", id, i, w, l)
							}
						}
					}
				}
			}
		}
	}
	i18n.Chinese = true
}

func TestCursorStaysVisibleWhenScrolling(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 9})
	press(m, "tab")
	for range m.rows {
		if name := current(m); name != "" && !strings.Contains(m.View(), "▌   "+name) {
			t.Fatalf("%s is selected but not visible", name)
		}
		press(m, "down")
	}
}

func TestSearch(t *testing.T) {
	m := testModel(t)
	press(m, "acme prod")
	if len(m.rows) != 3 || current(m) != "acme-web" {
		t.Fatalf("rows=%d current=%q", len(m.rows), current(m))
	}
	press(m, "esc")
	if m.search.Value() != "" {
		t.Fatal("esc should clear the search")
	}
	press(m, "tab", "left", "/", "acme-db")
	if current(m) != "acme-db" {
		t.Fatal("search must look inside collapsed groups")
	}
}

func TestAddHost(t *testing.T) {
	m := testModel(t)
	press(m, "tab", "a", "new-web", "tab", "root@10.9.9.9:2200", "tab")
	m.form.field("group").input.SetValue("initech")
	press(m, "tab", "prod,web", "tab", "right", "tab", " p w ", "ctrl+s")
	if m.screen != screenMain || current(m) != "new-web" {
		t.Fatalf("screen=%v current=%q err=%v", m.screen, current(m), m.form)
	}
	h := load(t, m).Host("new-web")
	if h.Group != "initech" || h.User != "root" || h.Addr != "10.9.9.9" || h.Port != 2200 || len(h.Tags) != 2 || h.Auth != store.AuthPassword {
		t.Fatalf("%+v", h)
	}
	if pw, _ := m.app.Client.Secrets.Get(h.ID); pw != " p w " {
		t.Fatalf("password %q", pw)
	}
	b, _ := os.ReadFile(filepath.Join(m.paths().HostsDir(), "initech.conf"))
	if strings.Contains(string(b), "p w") {
		t.Fatal("the password leaked into the config file")
	}
}

func TestFormRejectsBadInput(t *testing.T) {
	for _, in := range [][2]string{{"", "1.1.1.1"}, {"a/b", "1.1.1.1"}, {"acme-web", "1.1.1.1"}, {"list", "1.1.1.1"}, {"ok", ""}, {"ok", "h:99999"}, {"ok", "-oProxyCommand=x"}} {
		m := testModel(t)
		press(m, "tab", "a", in[0], "tab", in[1], "ctrl+s")
		if m.screen != screenForm || m.form.err == "" || len(load(t, m).Hosts) != 7 {
			t.Errorf("%q was accepted", in)
		}
	}
}

func TestEditKeepsWhatWasNotShown(t *testing.T) {
	m := testModel(t)
	press(m, "erp", "tab", "e", "-old", "ctrl+s")
	h := load(t, m).Host("globex-erp-old")
	if h == nil || h.ID != "globex-erp" || len(h.Extra) != 1 || h.Note != "CentOS 6" || h.Tags[0] != "prod" || h.User != "" {
		t.Fatalf("%+v", h)
	}
	press(m, "up", "up", "up", "up", "up", "up", "up")
	press(m, "e", "2", "tab", "tab", "2222", "ctrl+s")
	g := load(t, m).Group("acme2")
	if g.Port != 2222 || g.User != "root" || g.Jump != "acme-bastion" {
		t.Fatalf("%+v", g)
	}
}

func TestDelete(t *testing.T) {
	m := testModel(t)
	press(m, "tab", "x", "n")
	if len(load(t, m).Hosts) != 7 {
		t.Fatal("n must cancel")
	}
	press(m, "x", "y")
	if load(t, m).Host("acme-web") != nil || m.app.Client.Secrets.Has("acme-web") {
		t.Fatal("host or password still there")
	}
	press(m, "up", "up", "x", "m")
	db := load(t, m)
	if db.HasGroup("acme") || len(db.Hosts) != 6 || db.User(db.Host("acme-db")) != "root" {
		t.Fatal("m must keep the hosts and their settings")
	}
}

func TestNothingIsWrittenBeforeSetup(t *testing.T) {
	app := newApp(t)
	m := New(Options{App: app, Dark: true})
	if m.screen != screenInstall {
		t.Fatal("setup should be offered")
	}
	press(m, "esc", "tab", "a")
	if m.screen != screenInstall || app.Client.Store.Installed() {
		t.Fatal("adding needs the setup")
	}
	press(m, "y")
	if !app.Client.Store.Installed() {
		t.Fatal("not installed")
	}
}

func TestOutsideChangesAppear(t *testing.T) {
	m := testModel(t)
	press(m, "tab", "down")
	before := current(m)
	if err := m.app.Client.Store.Update(func(db *store.DB) error { return db.Add(&store.Host{Name: "aaa", Group: "aaa", Addr: "1.1.1.1"}) }); err != nil {
		t.Fatal(err)
	}
	m.Update(tickMsg{})
	if m.db.Host("aaa") == nil || current(m) != before {
		t.Fatalf("cursor moved from %s to %s", before, current(m))
	}
}

// Without brackets the port would become part of the address when saving.
func TestEditKeepsAnIPv6AddressWithPort(t *testing.T) {
	m := testModel(t)
	err := m.app.Client.Store.Update(func(db *store.DB) error {
		return db.Add(&store.Host{Name: "six", Addr: "fe80::1", User: "root", Port: 2200})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.reload("")
	press(m, "six", "tab", "e", "-b", "ctrl+s")
	if h := load(t, m).Host("six-b"); h == nil || h.Addr != "fe80::1" || h.Port != 2200 || h.User != "root" {
		t.Fatalf("%+v", h)
	}
}
