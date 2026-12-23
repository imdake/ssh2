// Package secret keeps passwords in the system keychain. Passwords travel over
// pipes only, never in arguments, files or logs.
package secret

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/imdake/ssh2/internal/i18n"
)

const service = "ssh2"

var ErrNotFound error = notFound{}

type notFound struct{}

func (notFound) Error() string { return i18n.T("没有保存密码", "No saved password") }

// Store keeps passwords by account. An account is a host ID, or the result of
// Sudo or Pending.
type Store interface {
	Get(account string) (string, error)
	Set(account, password string) error
	Delete(account string) error
	// Has does not read the password itself.
	Has(account string) bool
}

// Sudo is the account for a sudo password that differs from the login one.
func Sudo(id string) string { return id + "#sudo" }

// Pending is a password that was typed but has not been confirmed to work.
func Pending(id string) string { return id + "#pending" }

// System returns the keychain of this operating system.
func System() Store {
	if runtime.GOOS == "darwin" {
		return keychain{os.Getenv("SSH2_KEYCHAIN")}
	}
	return secretTool{}
}

// check refuses what the keychain tools would misread as another line or word.
func check(account, password string) error {
	if password == "" || strings.ContainsAny(password, "\r\n\x00") {
		return errors.New(i18n.T("密码不能为空，也不能包含换行", "Password cannot be empty or contain line breaks"))
	}
	if account == "" || strings.ContainsAny(account, "\"\\\r\n") {
		return errors.New(i18n.T("机器 ID 含有不能使用的符号", "The host ID has characters that cannot be used"))
	}
	return nil
}

// run starts a keychain tool. stdin is the only way for a password to get in.
func run(stdin string, name string, args ...string) (stdout, stderr string, err error) {
	cmd := exec.Command(name, args...)
	var out, errs bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &out, &errs
	err = cmd.Run()
	return out.String(), errs.String(), err
}

// keychain uses /usr/bin/security. An empty file means the login keychain.
type keychain struct{ file string }

// args adds the keychain file, which security expects last.
func (k keychain) args(a ...string) []string {
	if k.file != "" {
		a = append(a, k.file)
	}
	return a
}

func (k keychain) Has(account string) bool {
	_, _, err := run("", "/usr/bin/security", k.args("find-generic-password", "-s", service, "-a", account)...)
	return err == nil
}

func (k keychain) Get(account string) (string, error) {
	_, stderr, err := run("", "/usr/bin/security", k.args("find-generic-password", "-s", service, "-a", account, "-g")...)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 44 {
			return "", ErrNotFound
		}
		return "", errors.New(i18n.T("读取钥匙串失败：", "Cannot read the keychain: ") + strings.TrimSpace(stderr))
	}
	return parseSecurity(stderr)
}

// parseSecurity reads `password: "text"` or `password: 0x68C3A9  "h\303\251"`.
func parseSecurity(out string) (string, error) {
	for _, l := range strings.Split(out, "\n") {
		v, ok := strings.CutPrefix(l, "password: ")
		if !ok {
			continue
		}
		if h, ok := strings.CutPrefix(v, "0x"); ok {
			h, _, _ = strings.Cut(h, " ")
			b, err := hex.DecodeString(h)
			return string(b), err
		}
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			return v[1 : len(v)-1], nil
		}
	}
	return "", ErrNotFound
}

// Set reads the password back: "security -i" reports success after a failure.
func (k keychain) Set(account, password string) error {
	if err := check(account, password); err != nil {
		return err
	}
	// Commands on stdin keep the password out of the process list.
	line := fmt.Sprintf(`add-generic-password -U -s %s -l "ssh2: %s" -a "%s" -X %s`, service, account, account, hex.EncodeToString([]byte(password)))
	if k.file != "" {
		line += ` "` + k.file + `"`
	}
	_, stderr, err := run(line+"\n", "/usr/bin/security", "-i")
	if got, getErr := k.Get(account); getErr != nil || got != password {
		return errors.New(i18n.T("写入钥匙串失败：", "Cannot write to the keychain: ") + strings.TrimSpace(stderr))
	}
	return err
}

func (k keychain) Delete(account string) error {
	_, stderr, err := run("", "/usr/bin/security", k.args("delete-generic-password", "-s", service, "-a", account)...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 44 {
		return nil
	}
	if err != nil {
		return errors.New(i18n.T("删除钥匙串密码失败：", "Cannot delete from the keychain: ") + strings.TrimSpace(stderr))
	}
	return nil
}

// secretTool talks to GNOME Keyring, KWallet or KeePassXC through libsecret.
type secretTool struct{}

func (secretTool) run(stdin string, args ...string) (string, error) {
	if _, err := exec.LookPath("secret-tool"); err != nil {
		return "", errors.New(i18n.T("没有找到 secret-tool，请安装 libsecret-tools（Fedora 为 libsecret）", "secret-tool not found. Install libsecret-tools (libsecret on Fedora)"))
	}
	out, stderr, err := run(stdin, "secret-tool", args...)
	if err != nil && strings.TrimSpace(stderr) != "" {
		return "", errors.New(i18n.T("系统密码库出错：", "Secret service error: ") + strings.TrimSpace(stderr))
	}
	return out, err
}

func (s secretTool) Get(account string) (string, error) {
	out, err := s.run("", "lookup", "service", service, "account", account)
	var exit *exec.ExitError
	if errors.As(err, &exit) || (err == nil && out == "") {
		return "", ErrNotFound
	}
	return out, err
}

func (s secretTool) Has(account string) bool {
	_, err := s.Get(account)
	return err == nil
}

func (s secretTool) Set(account, password string) error {
	if err := check(account, password); err != nil {
		return err
	}
	if _, err := s.run(password, "store", "--label", "ssh2: "+account, "service", service, "account", account); err != nil {
		return err
	}
	if got, err := s.Get(account); err != nil || got != password {
		return errors.New(i18n.T("写入系统密码库失败", "Cannot write to the secret service"))
	}
	return nil
}

func (s secretTool) Delete(account string) error {
	if !s.Has(account) {
		return nil
	}
	_, err := s.run("", "clear", "service", service, "account", account)
	return err
}

// Memory is for tests.
type Memory map[string]string

func (m Memory) Get(a string) (string, error) {
	if p, ok := m[a]; ok {
		return p, nil
	}
	return "", ErrNotFound
}
func (m Memory) Has(a string) bool { _, ok := m[a]; return ok }
func (m Memory) Set(a, p string) error {
	if err := check(a, p); err != nil {
		return err
	}
	m[a] = p
	return nil
}
func (m Memory) Delete(a string) error { delete(m, a); return nil }
