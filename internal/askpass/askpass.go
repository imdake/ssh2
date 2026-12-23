// Package askpass answers password prompts for ssh. It runs as a separate,
// short-lived process that ssh starts through SSH_ASKPASS.
package askpass

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/store"
)

const (
	// Name is the file name that switches the program to askpass mode.
	Name = "ssh2-askpass"
	// EnvBatch forbids questions; EnvSession lets ssh2 offer to save a typed
	// password after the session.
	EnvBatch   = "SSH2_ASKPASS_BATCH"
	EnvSession = "SSH2_ASKPASS_SESSION"

	markLifetime = 10 * time.Minute
)

// ssh itself writes the user@host part, so a server cannot pretend to be
// another host to receive its password.
var (
	passwordPrompt    = regexp.MustCompile(`^([^@()\s]+)@(\S+)'s password: ?$`)
	interactivePrompt = regexp.MustCompile(`(?i)^\(([^@()\s]+)@([^()\s]+)\) (?:\S+'s )?(?:password|密码|口令)(?: for \S+)?\s*[:：]\s*$`)
)

// identity returns the login a password prompt is about.
func identity(prompt string) (user, host string, ok bool) {
	for _, re := range []*regexp.Regexp{passwordPrompt, interactivePrompt} {
		if m := re.FindStringSubmatch(prompt); m != nil {
			return m[1], m[2], true
		}
	}
	return "", "", false
}

// Main prints the answer for ssh and returns the exit code.
func Main(prompt string, st *store.Store, secrets secret.Store) int {
	user, host, isPassword := identity(prompt)
	account, notice := "", ""
	if isPassword {
		if db, err := st.Load(); err == nil {
			if h := db.HostByID(host); h != nil && db.LoginUser(h) == user {
				account = h.ID
			}
		}
	}
	if account != "" {
		if firstTry(st.Paths.StateDir, os.Getppid(), user+"@"+host) {
			pw, err := secrets.Get(account)
			if err == nil {
				fmt.Println(pw)
				return 0
			}
			if !errors.Is(err, secret.ErrNotFound) {
				notice = err.Error()
			}
		} else if secrets.Has(account) {
			notice = i18n.T("登录没有通过，保存的密码或动态码不对，请手动输入", "Login failed: the saved password or the one-time code is wrong. Type it by hand")
		}
	}
	if os.Getenv(EnvBatch) != "" {
		return 1
	}
	answer, err := ask(prompt, notice)
	if err != nil {
		return 1
	}
	if account != "" && answer != "" && os.Getenv(EnvSession) != "" {
		_ = secrets.Set(secret.Pending(account), answer)
	}
	fmt.Println(answer)
	return 0
}

// firstTry is true once per ssh process and login, so a wrong saved password
// is sent a single time and cannot lock the account.
func firstTry(stateDir string, pid int, who string) bool {
	dir := filepath.Join(stateDir, "tried")
	if os.MkdirAll(dir, 0o700) != nil {
		return false
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > markLifetime {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	name := fmt.Sprintf("%d-%x", pid, sha256.Sum256([]byte(who)))[:40]
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// ask talks to the terminal directly, because ssh owns stdin and stdout.
func ask(prompt, notice string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer tty.Close()
	if notice != "" {
		fmt.Fprintln(tty, notice)
	}
	fmt.Fprint(tty, prompt)
	if strings.Contains(prompt, "(yes/no") || strings.HasPrefix(prompt, "Username") {
		line, err := bufio.NewReader(tty).ReadString('\n')
		return strings.TrimRight(line, "\r\n"), err
	}
	return ReadHidden(tty)
}

// ReadHidden reads one line without echo and restores the terminal even when
// the user presses Ctrl-C.
func ReadHidden(tty *os.File) (string, error) {
	state, err := term.GetState(tty.Fd())
	if err != nil {
		return "", err
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-sig:
			_ = term.Restore(tty.Fd(), state)
			fmt.Fprintln(tty)
			os.Exit(130)
		case <-done:
		}
	}()
	b, err := term.ReadPassword(tty.Fd())
	fmt.Fprintln(tty)
	return string(b), err
}
