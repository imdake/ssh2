package sshx

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/store"
)

// ExpandHome replaces a leading ~/.
func ExpandHome(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, rest)
	}
	return p
}

// KeyPath makes a typed key path work from every folder.
func KeyPath(p string) string {
	if p == "" || strings.ContainsAny(p[:1], "/~%$") {
		return p
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// FindKey returns the private key to use for a host, or "" when there is none.
func (c *Client) FindKey(h *store.Host) string {
	if h.Key != "" {
		return ExpandHome(h.Key)
	}
	for _, n := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
		p := filepath.Join(c.paths().SSHDir, n)
		if _, err := os.Stat(p + ".pub"); err == nil {
			return p
		}
	}
	return ""
}

// CreateKey runs ssh-keygen in the terminal, so the user can set a passphrase.
func (c *Client) CreateKey() (string, error) {
	p := filepath.Join(c.paths().SSHDir, "id_ed25519")
	code, err := foreground(exec.Command("ssh-keygen", "-t", "ed25519", "-f", p))
	if err == nil && code != 0 {
		err = errors.New(i18n.T("没有生成密钥", "No key was created"))
	}
	return p, err
}

const installKey = `umask 077; IFS= read -r k; [ -n "$k" ] || exit 1; cd || exit 1; mkdir -p .ssh; f=.ssh/authorized_keys; touch "$f"; ` +
	`if ! grep -qxF -- "$k" "$f"; then [ -s "$f" ] && [ -n "$(tail -c 1 "$f")" ] && echo >>"$f"; printf '%s\n' "$k" >>"$f" || exit 1; fi; ` +
	`chmod go-w . .ssh "$f" 2>/dev/null; command -v restorecon >/dev/null 2>&1 && restorecon -R .ssh 2>/dev/null; exit 0`

// InstallKey appends the public key on the host. It may ask for a password.
func (c *Client) InstallKey(name, key string) error {
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		return err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(pub)), "\n")
	cmd := c.ssh(context.Background(), interactive, "-T", "-o", "ClearAllForwardings=yes", "--", name, "sh -c "+quote(installKey))
	cmd.Stdin = strings.NewReader(line + "\n")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if code, err := exitCode(cmd.Run()); err != nil || code != 0 {
		return errors.New(i18n.T("公钥没有装上。诊断：ssh2 doctor "+name, "The key was not installed. Diagnose: ssh2 doctor "+name))
	}
	return nil
}

// keyOnly are options that leave this key as the only way to log in.
func keyOnly(key string) []string {
	return []string{"-T", "-o", "ControlPath=none", "-o", "ClearAllForwardings=yes", "-o", "PreferredAuthentications=publickey",
		"-o", "PubkeyAuthentication=yes", "-o", "IdentitiesOnly=yes", "-i", key}
}

var acceptLine = regexp.MustCompile(`Server accepts key: .*(SHA256:[A-Za-z0-9+/]+)`)

// acceptedKey reports whether ssh -v shows a login with this key. The config
// may name other keys, and a login with one of those proves nothing.
func acceptedKey(out, key string) bool {
	m := acceptLine.FindAllStringSubmatch(out, -1)
	pub, err := os.ReadFile(key + ".pub")
	if len(m) == 0 || err != nil {
		return err == nil
	}
	f := strings.Fields(string(pub))
	if len(f) < 2 {
		return false
	}
	blob, err := base64.StdEncoding.DecodeString(f[1])
	sum := sha256.Sum256(blob)
	return err == nil && m[len(m)-1][1] == "SHA256:"+base64.RawStdEncoding.EncodeToString(sum[:])
}

// oldSignature lets RSA keys work on servers from before 2016.
var oldSignature = [2]string{"PubkeyAcceptedAlgorithms", "+ssh-rsa"}

// VerifyKey opens a new connection that may only use the key. An old server
// may need oldSignature, which is then saved for this host.
func (c *Client) VerifyKey(name, key string) error {
	try := func(extra ...string) (string, bool) {
		args := append(append(keyOnly(key), "-v", "-o", "ConnectTimeout=15"), extra...)
		out, err := c.ssh(context.Background(), interactive, append(args, "--", name, "true")...).CombinedOutput()
		return string(out), err == nil && acceptedKey(string(out), key)
	}
	out, ok := try()
	if ok {
		return nil
	}
	pub, _ := os.ReadFile(key + ".pub")
	isRSA := strings.HasPrefix(string(pub), "ssh-rsa ")
	if isRSA && strings.Contains(out, "no mutual signature algorithm") {
		if _, ok := try("-o", oldSignature[0]+"="+oldSignature[1]); ok {
			return c.Apply(&Fix{Host: name, Options: [][2]string{oldSignature}})
		}
	}
	if !isRSA && (strings.Contains(out, "Permission denied") || acceptLine.MatchString(out)) {
		return errors.New(i18n.T("用密钥登录失败。老系统可能不支持这种密钥，可以换 RSA：ssh2 setup --key ~/.ssh/id_rsa "+name,
			"Login with the key failed. Old systems may not support this key type, try RSA: ssh2 setup --key ~/.ssh/id_rsa "+name))
	}
	return errors.New(i18n.T("用密钥登录失败", "Login with the key failed"))
}

// UseKey switches the saved host to key login.
func (c *Client) UseKey(name, key string) error {
	return c.Store.Update(func(db *store.DB) error {
		h := db.Host(name)
		if h == nil {
			return errText("%s", name)
		}
		h.Auth = store.AuthKey
		// ssh finds the default names in ~/.ssh by itself.
		standard := !(c.paths().Custom || filepath.Dir(key) != c.paths().SSHDir || !strings.HasPrefix(filepath.Base(key), "id_"))
		if ExpandHome(h.Key) != key && (h.Key != "" || !standard) {
			h.Key = key
		}
		return nil
	})
}

const rollbackSeconds = 60

// disablePassword edits sshd on the host. sshd uses the first value it finds,
// so the new lines go in front. A background timer restores the old file unless
// the marker is removed after a second login worked.
var disablePassword = strings.NewReplacer("@SECONDS@", fmt.Sprint(rollbackSeconds)).Replace(`#!/bin/sh
set -u
PATH=$PATH:/usr/sbin:/sbin:/usr/local/sbin
main=/etc/ssh/sshd_config
marker=/var/run/ssh2-rollback
[ -f "$main" ] || { echo "no $main"; exit 1; }
sshd=$(command -v sshd) || { echo "sshd not found"; exit 1; }
reload() {
  systemctl reload sshd 2>/dev/null || systemctl reload ssh 2>/dev/null || service sshd reload 2>/dev/null ||
  service ssh reload 2>/dev/null || /etc/init.d/sshd reload 2>/dev/null || /etc/init.d/ssh reload 2>/dev/null ||
  kill -HUP "$(cat /var/run/sshd.pid 2>/dev/null)" 2>/dev/null
}
if [ -e "$marker" ]; then echo "another change is waiting for confirmation"; exit 1; fi
backup=$main.ssh2-backup
cp -p "$main" "$backup" || exit 1
{ printf '# added by ssh2, original in %s\nPasswordAuthentication no\nChallengeResponseAuthentication no\n\n' "$backup"; cat "$backup"; } >"$main" || { cp -p "$backup" "$main"; exit 1; }
if ! "$sshd" -t; then cp -p "$backup" "$main"; echo "sshd rejected the change, restored"; exit 1; fi
if ! "$sshd" -T 2>/dev/null | grep -qi '^passwordauthentication no'; then
  if "$sshd" -T >/dev/null 2>&1; then cp -p "$backup" "$main"; echo "the change has no effect, restored"; exit 1; fi
fi
: >"$marker"
( trap '' HUP; sleep @SECONDS@; if [ -e "$marker" ]; then cp -p "$backup" "$main"; reload; rm -f "$marker"; fi ) >/dev/null 2>&1 </dev/null &
if ! reload; then cp -p "$backup" "$main"; rm -f "$marker"; echo "could not reload sshd, restored"; exit 1; fi
`)

// scriptMessages translates what the script prints. The script itself stays
// English, because old servers may not handle other characters.
var scriptMessages = strings.NewReplacer(
	"no /etc/ssh/sshd_config", "服务器上没有 /etc/ssh/sshd_config",
	"sshd not found", "服务器上找不到 sshd",
	"another change is waiting for confirmation", "上一次修改还在等待确认，请一分钟后再试",
	"sshd rejected the change, restored", "sshd 不接受这个修改，已恢复原设置",
	"the change has no effect, restored", "修改没有生效，已恢复原设置",
	"could not reload sshd, restored", "无法重新加载 sshd，已恢复原设置",
)

// DisablePassword turns password login off and proves that the key still works.
// If it does not, the host restores itself within a minute.
func (c *Client) DisablePassword(name, key string) error {
	db, err := c.Store.Load()
	if err != nil {
		return err
	}
	h := db.Host(name)
	if h == nil {
		return errText("%s", name)
	}
	if err := c.asRoot(h, disablePassword); err != nil {
		if i18n.Chinese {
			return errors.New(scriptMessages.Replace(err.Error()))
		}
		return err
	}
	time.Sleep(time.Second)
	if err := c.VerifyKey(name, key); err != nil {
		return fmt.Errorf(i18n.T("%w，服务器会在 %d 秒内自动恢复", "%w, the host restores itself within %d seconds"), err, rollbackSeconds)
	}
	if err := c.asRoot(h, "rm -f /var/run/ssh2-rollback\n"); err != nil {
		return fmt.Errorf(i18n.T("无法确认修改，服务器会自动恢复：%w", "Could not confirm the change, the host will restore itself: %w"), err)
	}
	out, _ := c.ssh(context.Background(), batch, "-T", "-o", "PubkeyAuthentication=no", "-o", "PreferredAuthentications=none", "--", name, "true").CombinedOutput()
	if m := denied.FindAllStringSubmatch(string(out), -1); len(m) > 0 && strings.Contains(m[len(m)-1][1], "password") {
		return errors.New(i18n.T("服务器仍然接受密码，请手动检查 sshd_config", "The server still accepts passwords, check sshd_config by hand"))
	}
	return nil
}

// asRoot runs a script with root rights and returns its message as the error.
func (c *Client) asRoot(h *store.Host, script string) error {
	dir, err := os.MkdirTemp("", "ssh2-setup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	job := Job{Command: script, Sudo: true, LogDir: dir, Parallel: 1}
	var res Result
	if err := c.Run(context.Background(), []*store.Host{h}, job, func(r Result) { res = r }); err != nil {
		return err
	}
	if res.OK() {
		return nil
	}
	if res.Err != "" {
		return errors.New(res.Err)
	}
	b, _ := os.ReadFile(res.Log)
	return errors.New(firstLines(string(b), 3))
}
