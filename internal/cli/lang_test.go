package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/settings"
)

func TestOptionErrorsInBothLanguages(t *testing.T) {
	a := newApp(t)
	defer func() { i18n.Chinese = false }()
	for _, c := range []struct {
		args   []string
		zh, en string
	}{
		{[]string{"add", "--bad"}, "不认识的参数：-bad", "Unknown option: -bad"},
		{[]string{"add", "-g"}, "参数后面缺少内容：-g", "Option needs a value: -g"},
		{[]string{"add", "--=x"}, "参数写法不对：--=x", "Bad option: --=x"},
		{[]string{"run", "-p", "x"}, `参数 -p 的值不对："x"`, `Bad value for -p: "x"`},
		{[]string{"run", "-sudo=x"}, `参数 -sudo 的值不对："x"`, `Bad value for -sudo: "x"`},
		{[]string{"run", "-h"}, "（默认 5）", "(default 5)"},
	} {
		for _, zh := range []bool{true, false} {
			i18n.Chinese = zh
			want := c.en
			if zh {
				want = c.zh
			}
			if out, _ := call(t, a, "", c.args...); !strings.Contains(out, want) {
				t.Errorf("%v: missing %q in:\n%s", c.args, want, out)
			}
		}
	}
}

// Help must not mix languages.
func TestHelpIsTranslated(t *testing.T) {
	a := newApp(t)
	defer func() { i18n.Chinese = false }()
	calls := [][]string{{"help"}, {"group", "edit", "-h"}, {"group", "rm", "-h"}}
	for _, name := range []string{"import", "doctor", "setup", "run", "init", "list", "add", "edit", "rm", "passwd", "lang"} {
		calls = append(calls, []string{name, "-h"})
	}
	for _, args := range calls {
		i18n.Chinese = true
		out, _ := call(t, a, "", args...)
		for _, word := range []string{"<name>", "<group>", "Usage", "default", " group]", " tag]", "options", " string", " value"} {
			if strings.Contains(out, word) {
				t.Errorf("%v: %q in the Chinese help:\n%s", args, word, out)
			}
		}
		i18n.Chinese = false
		out, _ = call(t, a, "", args...)
		for _, r := range out {
			if r >= 0x2e80 {
				t.Errorf("%v: Chinese in the English help:\n%s", args, out)
				break
			}
		}
	}
}

func TestLang(t *testing.T) {
	a := newApp(t)
	a.Assets = os.DirFS("../..")
	defer func() { i18n.Chinese = false }()
	t.Setenv("SSH2_LANG", "")
	t.Setenv("LC_ALL", "en_US.UTF-8")
	if out, code := call(t, a, "", "lang", "zh"); code != 0 || !strings.Contains(out, "语言已保存：简体中文") {
		t.Fatalf("%d %s", code, out)
	}
	p := a.Client.Store.Paths
	conf, err := settings.Load(p)
	if err != nil || conf.Language != "zh" || !conf.CheckStatus {
		t.Fatalf("%+v %v", conf, err)
	}
	b, _ := os.ReadFile(filepath.Join(p.ConfigDir, "config.toml"))
	if !strings.Contains(string(b), "# 界面语言") || strings.Count(string(b), "language =") != 1 {
		t.Fatalf("the rest of the file must stay:\n%s", b)
	}
	if out, code := call(t, a, "", "lang", "fr"); code != 2 {
		t.Fatalf("%d %s", code, out)
	}
	if out, _ := call(t, a, "", "lang", "auto"); !strings.Contains(out, "Language saved: same as the system") {
		t.Fatal(out)
	}
	if conf, _ := settings.Load(p); conf.Language != "" {
		t.Fatalf("%+v", conf)
	}
}
