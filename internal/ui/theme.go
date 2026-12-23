package ui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/lipgloss"

	"github.com/imdake/ssh2/internal/i18n"
)

// Palette is the set of colors of a theme, as "#rrggbb".
type Palette struct {
	Text     string `toml:"text"`
	Muted    string `toml:"muted"`
	Accent   string `toml:"accent"`
	Border   string `toml:"border"`
	Selected string `toml:"selected"`
	Danger   string `toml:"danger"`
	Warn     string `toml:"warn"`
	OK       string `toml:"ok"`
}

// Config is the content of theme.toml.
type Config struct {
	Theme   string            `toml:"theme"`
	Mode    string            `toml:"mode"`
	Border  string            `toml:"border"`
	Density string            `toml:"density"`
	Columns []string          `toml:"columns"`
	Dark    Palette           `toml:"dark"`
	Light   Palette           `toml:"light"`
	Tags    map[string]string `toml:"tags"`
}

const defaultTheme = "default"

func defaultConfig() Config {
	return Config{
		Theme:   defaultTheme,
		Mode:    "auto",
		Border:  "line",
		Density: "compact",
		Columns: []string{"name", "tags", "status"},
		Dark: Palette{
			Text: "#c8d0e0", Muted: "#6b7489", Accent: "#7aa2f7", Border: "#343b4d",
			Selected: "#283047", Danger: "#f7768e", Warn: "#e0af68", OK: "#9ece6a",
		},
		Light: Palette{
			Text: "#2b3245", Muted: "#8089a0", Accent: "#2e5fd0", Border: "#d3d8e4",
			Selected: "#e4eaf8", Danger: "#c8374f", Warn: "#a56a00", OK: "#3f7d1c",
		},
		Tags: map[string]string{"prod": "danger", "test": "warn", "dev": "ok"},
	}
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

var themeName = regexp.MustCompile(`^[\w-]+$`)

func themeDir(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "themes")
}

// loadConfigAs layers defaults, the theme file and the config file, in that
// order. A non-empty theme replaces the one named in the config file.
func loadConfigAs(path, theme string, builtin fs.FS) (Config, error) {
	c := defaultConfig()
	b, err := os.ReadFile(path)
	if err != nil && (theme == "" || !os.IsNotExist(err)) {
		return c, err
	}
	named := struct {
		Theme string `toml:"theme"`
	}{defaultTheme}
	if _, err := toml.Decode(string(b), &named); err != nil {
		return c, err
	}
	if theme == "" {
		theme = named.Theme
	}
	if !themeName.MatchString(theme) {
		return c, fmt.Errorf(i18n.T("不支持的值：", "unsupported value: ")+"theme = %q", theme)
	}
	if theme != defaultTheme {
		// A theme file may only set colors.
		colors := struct {
			Dark  *Palette          `toml:"dark"`
			Light *Palette          `toml:"light"`
			Tags  map[string]string `toml:"tags"`
		}{&c.Dark, &c.Light, c.Tags}
		b, err := os.ReadFile(filepath.Join(themeDir(path), theme+".toml"))
		if os.IsNotExist(err) && builtin != nil {
			b, err = fs.ReadFile(builtin, "themes/"+theme+".toml")
		}
		if err != nil {
			return c, err
		}
		if _, err := toml.Decode(string(b), &colors); err != nil {
			return c, err
		}
	}
	if _, err := toml.Decode(string(b), &c); err != nil {
		return c, err
	}
	c.Theme = theme
	return c, c.validate()
}

// configStamp changes when the config file or any theme file changes. It is
// empty when there is no config file.
func configStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprint(&b, info.ModTime().UnixNano())
	files, _ := filepath.Glob(filepath.Join(themeDir(path), "*.toml"))
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			fmt.Fprint(&b, " ", f, info.ModTime().UnixNano())
		}
	}
	return b.String()
}

// validate rejects the whole file, so that a typo is noticed.
func (c Config) validate() error {
	oneOf := func(key, v string, allowed ...string) error {
		for _, a := range allowed {
			if v == a {
				return nil
			}
		}
		return fmt.Errorf(i18n.T("不支持的值：", "unsupported value: ")+"%s = %q", key, v)
	}
	if err := oneOf("mode", c.Mode, "auto", "dark", "light"); err != nil {
		return err
	}
	if err := oneOf("border", c.Border, "line", "rounded", "none"); err != nil {
		return err
	}
	if err := oneOf("density", c.Density, "compact", "comfortable"); err != nil {
		return err
	}
	for _, col := range c.Columns {
		if err := oneOf("columns", col, "name", "tags", "address", "last", "status"); err != nil {
			return err
		}
	}
	for _, p := range []Palette{c.Dark, c.Light} {
		for _, v := range []string{p.Text, p.Muted, p.Accent, p.Border, p.Selected, p.Danger, p.Warn, p.OK} {
			if !hexColor.MatchString(v) {
				return fmt.Errorf(i18n.T("颜色应为 #rrggbb：%q", "colors must look like #rrggbb: %q"), v)
			}
		}
	}
	for tag, v := range c.Tags {
		if c.Dark.lookup(v) == "" {
			return fmt.Errorf(i18n.T("不支持的值：", "unsupported value: ")+"tags.%s = %q", tag, v)
		}
	}
	return nil
}

// lookup resolves a palette name or a literal hex color.
func (p Palette) lookup(v string) string {
	switch v {
	case "text":
		return p.Text
	case "muted":
		return p.Muted
	case "accent":
		return p.Accent
	case "danger":
		return p.Danger
	case "warn":
		return p.Warn
	case "ok":
		return p.OK
	}
	if hexColor.MatchString(v) {
		return v
	}
	return ""
}

type styles struct {
	text, muted, accent, border, danger, warn, ok, title lipgloss.Style
	selected                                             lipgloss.Color
	tags                                                 map[string]lipgloss.Style
}

func newStyles(c Config, dark bool) styles {
	p := c.Light
	if dark {
		p = c.Dark
	}
	fg := func(v string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(v))
	}
	s := styles{
		text: fg(p.Text), muted: fg(p.Muted), accent: fg(p.Accent), border: fg(p.Border),
		danger: fg(p.Danger), warn: fg(p.Warn), ok: fg(p.OK),
		title:    fg(p.Text).Bold(true),
		selected: lipgloss.Color(p.Selected),
		tags:     map[string]lipgloss.Style{},
	}
	for tag, v := range c.Tags {
		s.tags[tag] = fg(p.lookup(v))
	}
	return s
}

// tag returns the color of a tag. Tags without one are muted.
func (s styles) tag(name string) lipgloss.Style {
	if st, ok := s.tags[name]; ok {
		return st
	}
	return s.muted
}
