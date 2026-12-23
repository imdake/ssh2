package ui

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/imdake/ssh2/internal/settings"
)

type themeItem struct {
	name string
	cfg  Config
	err  error
}

// picker previews themes on the live screen and can restore the old look.
type picker struct {
	items       []themeItem
	cur         int
	oldCfg      Config
	oldDark     bool
	modeChanged bool
}

// openPicker lists the themes in the config folder and the built-in ones.
func (m *Model) openPicker() {
	p := &picker{oldCfg: m.cfg, oldDark: m.dark}
	files, _ := filepath.Glob(filepath.Join(themeDir(m.paths().ThemeFile()), "*.toml"))
	if m.app.Assets != nil {
		builtin, _ := fs.Glob(m.app.Assets, "themes/*.toml")
		files = append(files, builtin...)
	}
	var names []string
	for _, f := range files {
		if n := strings.TrimSuffix(filepath.Base(f), ".toml"); n != defaultTheme && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	names = append([]string{defaultTheme}, names...)
	for i, n := range names {
		c, err := m.loadTheme(n)
		p.items = append(p.items, themeItem{n, c, err})
		if n == m.cfg.Theme {
			p.cur = i
		}
	}
	m.picker, m.screen = p, screenTheme
}

func (m *Model) updatePicker(k tea.KeyMsg) {
	p := m.picker
	switch k.String() {
	case "up", "k":
		p.cur = max(0, p.cur-1)
	case "down", "j":
		p.cur = min(len(p.items)-1, p.cur+1)
	case "left", "right", "h", "l", "t":
		m.dark = !m.dark
		p.modeChanged = true
	case "enter":
		m.saveTheme()
		return
	case "esc", "q":
		m.cfg, m.dark = p.oldCfg, p.oldDark
		m.restyle()
		m.screen = screenMain
		return
	}
	// Take only the colors, so borders and density tried with b and s stay.
	if it := p.items[p.cur]; it.err == nil {
		m.cfg.Theme, m.cfg.Dark, m.cfg.Light, m.cfg.Tags = it.name, it.cfg.Dark, it.cfg.Light, it.cfg.Tags
	}
	m.restyle()
}

// saveTheme writes the choice to theme.toml and keeps the rest of the file.
func (m *Model) saveTheme() {
	p := m.picker
	it := p.items[p.cur]
	if it.err != nil {
		return
	}
	set := [][2]string{{"theme", it.name}}
	if p.modeChanged {
		mode := "light"
		if m.dark {
			mode = "dark"
		}
		m.cfg.Mode = mode
		set = append(set, [2]string{"mode", mode})
	}
	m.screen = screenMain
	if err := updateConfigFile(m.paths().ThemeFile(), set); err != nil {
		m.notify(m.t("主题没有保存，只在本次有效：", "Theme not saved, this session only: ")+firstLine(err), true)
		return
	}
	m.cfgStamp = configStamp(m.paths().ThemeFile())
	m.notify(m.t("已保存主题 ", "Saved theme ")+it.name, false)
}

// updateConfigFile changes top-level string keys and leaves comments alone.
func updateConfigFile(path string, set [][2]string) error {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	s := string(b)
	for _, kv := range set {
		s = settings.SetTopLevel(s, kv[0], kv[1])
	}
	var check Config
	if _, err := toml.Decode(s, &check); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(s), 0o644)
}

func (m *Model) pickerKeys() string {
	return m.keys("↑↓", m.t("预览", "preview"), "←→", m.t("深浅", "dark/light"), "↵", m.t("保存", "save"), "Esc", m.t("取消", "cancel"))
}

func (m *Model) pickerView() []string {
	p := m.picker
	lines := []string{m.st.title.Render(m.t("主题", "Themes")), ""}
	from, to := window(len(p.items), p.cur, m.h-12)
	for i := from; i < to; i++ {
		it := p.items[i]
		mark, st := "  ", m.st.text
		if i == p.cur {
			mark, st = m.st.accent.Render("▌ "), m.st.title
		}
		if it.err != nil {
			lines = append(lines, mark+m.st.muted.Render(cell(it.name, 14))+m.st.warn.Render(firstLine(it.err)))
			continue
		}
		c := it.cfg.Light
		if m.dark {
			c = it.cfg.Dark
		}
		swatch := ""
		for _, v := range []string{c.Text, c.Accent, c.OK, c.Warn, c.Danger} {
			swatch += lipgloss.NewStyle().Foreground(lipgloss.Color(v)).Render("■ ")
		}
		lines = append(lines, mark+st.Render(cell(it.name, 14))+swatch)
	}
	return append(lines, "", "  "+m.choice(m.dark, m.t("深色", "Dark"))+"   "+m.choice(!m.dark, m.t("浅色", "Light")))
}
