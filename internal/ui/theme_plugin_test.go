package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/settings"
)

const testConfig = `# my notes
theme  = "default"   # keep this comment
border = "rounded"

[tags]
prod = "danger"
`

func write(t *testing.T, path, s string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
}

func themedModel(t *testing.T) (*Model, string) {
	t.Helper()
	m := testModel(t)
	path := m.paths().ThemeFile()
	write(t, path, testConfig, 0o644)
	write(t, filepath.Join(themeDir(path), "aa.toml"), "border = \"none\"\n[dark]\naccent = \"#112233\"\n", 0o644)
	write(t, filepath.Join(themeDir(path), "ab.toml"), "[dark]\naccent = \"blue\"\n", 0o644)
	m = New(m.opts)
	press(m, "tab")
	return m, path
}

func TestPicker(t *testing.T) {
	m, path := themedModel(t)
	press(m, "t", "down")
	if m.cfg.Dark.Accent != "#112233" || m.cfg.Border != "rounded" {
		t.Fatalf("preview should change colors only: %+v", m.cfg)
	}
	press(m, "right", "esc")
	if m.cfg.Dark.Accent != defaultConfig().Dark.Accent || !m.dark {
		t.Fatal("esc should restore the old look")
	}
	press(m, "t", "down", "down", "enter")
	if b, _ := os.ReadFile(path); string(b) != testConfig || m.screen != screenTheme {
		t.Fatal("cancel and a broken theme must not write the file")
	}
	press(m, "up", "right", "enter")
	b, _ := os.ReadFile(path)
	for _, want := range []string{"# my notes", `theme  = "aa"   # keep this comment`, `mode = "light"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q in:\n%s", want, b)
		}
	}
	if again := New(m.opts); again.dark || again.cfg.Dark.Accent != "#112233" || again.cfg.Border != "rounded" {
		t.Fatalf("saved theme was not loaded: %+v", again.cfg)
	}
}

func TestShippedThemesAreValid(t *testing.T) {
	m := testModel(t)
	files, _ := filepath.Glob("../../themes/*.toml")
	if len(files) == 0 {
		t.Fatal("no themes")
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".toml")
		c, err := m.loadTheme(name)
		if err != nil || c.Dark == defaultConfig().Dark || c.Light == defaultConfig().Light {
			t.Errorf("%s: err=%v, or its colors were not applied", name, err)
		}
	}
}

// finish presses the last key and waits for the plugin it starts.
func finish(t *testing.T, m *Model, key rune) {
	t.Helper()
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
	if cmd == nil {
		t.Fatal("nothing was started")
	}
	m.Update(cmd())
}

func TestShippedPlugins(t *testing.T) {
	m := testModel(t)
	if err := settings.Prepare(m.paths(), m.app.Assets); err != nil {
		t.Fatal(err)
	}
	press(m, "tab", "p", "c")
	if m.screen != screenTrust || m.running {
		t.Fatal("the first run must ask")
	}
	finish(t, m, 'y')
	if m.outputErr != nil || !strings.Contains(m.output, "Host acme-web") || !strings.Contains(m.output, "ProxyJump acme-bastion") {
		t.Fatalf("err=%v output:\n%s", m.outputErr, m.output)
	}
	m = New(m.opts) // approval survives a restart
	press(m, "tab", "p")
	finish(t, m, 'c')
	press(m, "esc")
	write(t, filepath.Join(m.paths().PluginDir(), "ssh-config", "run.sh"), "#!/bin/sh\necho changed\n", 0o755)
	press(m, "p", "c")
	if m.screen != screenTrust {
		t.Fatal("a changed plugin must ask again")
	}
	press(m, "esc", "esc", "up", "p", "i")
	finish(t, m, 'y')
	if m.outputErr != nil || strings.Count(m.output, "ansible_host=") != 4 {
		t.Fatalf("err=%v output:\n%s", m.outputErr, m.output)
	}
}

func TestPluginProblemsAreShown(t *testing.T) {
	m := testModel(t)
	dir := m.paths().PluginDir()
	os.RemoveAll(dir)
	write(t, filepath.Join(dir, "a", "plugin.toml"), "name=\"a\"\n[[actions]]\nkey=\"x\"\ntitle=\"x\"\nrun=[\"./x.sh\"]\n", 0o644)
	write(t, filepath.Join(dir, "a", "x.sh"), "#!/bin/sh\nprintf '\\033[2Jhello\\007'\nexit 3\n", 0o755)
	write(t, filepath.Join(dir, "b", "plugin.toml"), "name=", 0o644)
	press(m, "tab", "p")
	if len(m.menu) != 2 || m.menu[1].err == nil {
		t.Fatalf("%+v", m.menu)
	}
	press(m, "x")
	finish(t, m, 'y')
	if m.outputErr == nil || m.output != "hello" {
		t.Fatalf("err=%v output=%q", m.outputErr, m.output)
	}
}

func TestLanguageKeyIsRemembered(t *testing.T) {
	m := testModel(t)
	defer func() { i18n.Chinese = true }()
	press(m, "tab", "L")
	if conf, err := settings.Load(m.paths()); err != nil || conf.Language != "en" || i18n.Chinese {
		t.Fatalf("%+v %v", conf, err)
	}
	press(m, "L")
	if conf, _ := settings.Load(m.paths()); conf.Language != "zh" {
		t.Fatalf("%+v", conf)
	}
}
