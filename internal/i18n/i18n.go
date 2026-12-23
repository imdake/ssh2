// Package i18n picks Chinese or English text.
package i18n

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Chinese is set at startup, and again when the user changes the language.
var Chinese bool

// Detect picks the language: SSH2_LANG first, then the saved choice, then the
// language of the system.
func Detect(choice string) bool {
	if v := os.Getenv("SSH2_LANG"); v != "" {
		choice = v
	}
	if choice != "" && choice != "auto" {
		return isChinese(choice)
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := os.Getenv(k)
		// macOS sets LANG=C.UTF-8 when nothing else did, so it is not a choice.
		if v == "" || k == "LANG" && (v == "C" || strings.HasPrefix(v, "C.")) {
			continue
		}
		return isChinese(v)
	}
	return isChinese(systemLanguage())
}

func isChinese(lang string) bool { return strings.HasPrefix(lang, "zh") }

// systemLanguage asks macOS for the first language in the system settings. It
// is a variable so that tests do not depend on the computer.
var systemLanguage = func() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	out, _ := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	return strings.TrimLeft(string(out), "( \t\r\n\"")
}

// T returns the text in the current language.
func T(zh, en string) string {
	if Chinese {
		return zh
	}
	return en
}
