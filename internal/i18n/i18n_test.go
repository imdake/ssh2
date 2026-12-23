package i18n

import "testing"

func TestDetect(t *testing.T) {
	old := systemLanguage
	defer func() { systemLanguage = old }()
	for _, c := range []struct {
		env, choice, lcAll, lang, system string
		want                             bool
	}{
		{want: false},
		{lang: "zh_CN.UTF-8", want: true},
		{lang: "en_US.UTF-8", system: "zh-Hans-CN", want: false},
		{lang: "C.UTF-8", system: "zh-Hans-CN", want: true},
		{lang: "C.UTF-8", system: "en-US", want: false},
		{system: "zh-Hans-CN", want: true},
		{lcAll: "C", lang: "zh_CN.UTF-8", want: false},
		{lcAll: "en_US.UTF-8", choice: "zh", want: true},
		{lang: "zh_CN.UTF-8", choice: "en", want: false},
		{lang: "zh_CN.UTF-8", choice: "auto", want: true},
		{env: "en", choice: "zh", want: false},
		{env: "zh", choice: "en", want: true},
	} {
		t.Setenv("SSH2_LANG", c.env)
		t.Setenv("LC_ALL", c.lcAll)
		t.Setenv("LC_MESSAGES", "")
		t.Setenv("LANG", c.lang)
		systemLanguage = func() string { return c.system }
		if got := Detect(c.choice); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}
