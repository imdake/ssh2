// Package settings reads ~/.config/ssh2/config.toml and creates the config
// folder on the first run.
package settings

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/imdake/ssh2/internal/store"
)

// Settings are the options in config.toml. template explains each of them.
type Settings struct {
	Language     string   `toml:"language"`
	CheckStatus  bool     `toml:"check_status"`
	AfterSession string   `toml:"after_session"`
	TabColor     bool     `toml:"tab_color"`
	AlertTags    []string `toml:"alert_tags"`
}

const template = `# ssh2 设置 / settings。样式在 theme.toml，机器在 ~/.ssh/ssh2.d/

# 界面语言 / language: zh, en，留空跟随系统
language = ""

# 打开时检查机器是否在线（只连一下 SSH 端口，5 分钟内不重复）
# Check the SSH port of each host at start, at most every 5 minutes
check_status = true

# 退出会话后 / after a session: list 回到列表, exit 直接退出
after_session = "list"

# 重要机器的标签：iTerm 标签页变红，批量执行前要求输入确认
# Tags of important hosts: red iTerm tab, typed confirmation before "run"
alert_tags = ["prod"]
tab_color  = true
`

func file(p store.Paths) string { return filepath.Join(p.ConfigDir, "config.toml") }

// Load fills in the defaults for everything the file does not set.
func Load(p store.Paths) (Settings, error) {
	s := Settings{CheckStatus: true, AfterSession: "list", TabColor: true, AlertTags: []string{"prod"}}
	_, err := toml.DecodeFile(file(p), &s)
	if os.IsNotExist(err) {
		err = nil
	}
	return s, err
}

// SetLanguage saves "zh", "en", or "" for the language of the system. The rest
// of the file stays as it is.
func SetLanguage(p store.Paths, lang string) error {
	b, err := os.ReadFile(file(p))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	s := SetTopLevel(string(b), "language", lang)
	var check Settings
	if _, err := toml.Decode(s, &check); err != nil {
		return err
	}
	return os.WriteFile(file(p), []byte(s), 0o644)
}

// SetTopLevel replaces a value above the first table, or adds it at the top.
func SetTopLevel(src, key, value string) string {
	re := regexp.MustCompile(`^(\s*` + regexp.QuoteMeta(key) + `\s*=\s*)("[^"]*"|'[^']*')`)
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "[") {
			break
		}
		if g := re.FindStringSubmatch(l); g != nil {
			lines[i] = g[1] + `"` + value + `"` + l[len(g[0]):]
			return strings.Join(lines, "\n")
		}
	}
	return key + ` = "` + value + "\"\n" + src
}

// Prepare writes the default files when the config folder does not exist.
func Prepare(p store.Paths, assets fs.FS) error {
	if _, err := os.Stat(p.ConfigDir); !os.IsNotExist(err) {
		return err
	}
	if err := store.WriteFile(file(p), []byte(template), 0o644); err != nil {
		return err
	}
	if b, err := fs.ReadFile(assets, "theme.toml"); err == nil {
		if err := store.WriteFile(p.ThemeFile(), b, 0o644); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(p.ConfigDir, "themes"), 0o755); err != nil {
		return err
	}
	return fs.WalkDir(assets, "plugins", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(assets, path)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(string(b), "#!") {
			mode = 0o755
		}
		return store.WriteFile(filepath.Join(p.ConfigDir, filepath.FromSlash(path)), b, mode)
	})
}
