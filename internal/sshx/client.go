// Package sshx drives the system ssh program.
package sshx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/imdake/ssh2/internal/askpass"
	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/secret"
	"github.com/imdake/ssh2/internal/store"
)

// Client runs ssh for the hosts in Store, with the passwords in Secrets.
type Client struct {
	Store   *store.Store
	Secrets secret.Store
}

func (c *Client) paths() store.Paths { return c.Store.Paths }

var sshVersion = sync.OnceValues(func() (int, int) {
	out, _ := exec.Command("ssh", "-V").CombinedOutput()
	m := regexp.MustCompile(`OpenSSH_(\d+)\.(\d+)`).FindStringSubmatch(string(out))
	if m == nil {
		return 0, 0
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major, minor
})

// AutofillSupported needs OpenSSH 8.5: before 8.4 askpass cannot be forced, and
// before 8.5 a server can fake the prompt of another host.
func AutofillSupported() bool {
	major, minor := sshVersion()
	return major > 8 || (major == 8 && minor >= 5)
}

// AskpassPath is a link to this program under the name that selects askpass
// mode. It is refreshed in case the program moved.
func (c *Client) AskpassPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	link := filepath.Join(c.paths().StateDir, "bin", askpass.Name)
	if target, err := os.Readlink(link); err == nil && target == self {
		return link, nil
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		return "", err
	}
	tmp := link + "." + strconv.Itoa(os.Getpid())
	os.Remove(tmp)
	if err := os.Symlink(self, tmp); err != nil {
		return "", err
	}
	return link, os.Rename(tmp, link)
}

// mode says whether ssh may ask the user for something.
type mode int

const (
	interactive mode = iota // may ask the user
	session                 // may ask, and typed passwords can be saved later
	batch                   // never asks
)

// command prepares a program that is, or starts, ssh. Passwords come from the
// askpass helper if the ssh version can be trusted with that.
func (c *Client) command(ctx context.Context, m mode, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = os.Environ()
	link, err := c.AskpassPath()
	if err == nil && AutofillSupported() {
		cmd.Env = append(cmd.Env, "SSH_ASKPASS="+link, "SSH_ASKPASS_REQUIRE=force")
		switch m {
		case batch:
			cmd.Env = append(cmd.Env, askpass.EnvBatch+"=1")
		case session:
			cmd.Env = append(cmd.Env, askpass.EnvSession+"=1")
		}
	}
	return cmd
}

// ssh prepares an ssh call. In batch mode it gives up instead of waiting.
func (c *Client) ssh(ctx context.Context, m mode, args ...string) *exec.Cmd {
	all := c.paths().SSHArgs()
	if m == batch {
		all = append(all, "-o", "NumberOfPasswordPrompts=1", "-o", "ConnectTimeout=10", "-o", "ControlPath=none")
		if !AutofillSupported() {
			all = append(all, "-o", "BatchMode=yes")
		}
	}
	cmd := c.command(ctx, m, "ssh", append(all, args...)...)
	if m == batch {
		cmd.WaitDelay = 2 * time.Second
	}
	return cmd
}

// foreground gives the terminal to a program and ignores Ctrl-C meanwhile.
func foreground(cmd *exec.Cmd) (int, error) {
	sig := make(chan os.Signal, 8)
	signal.Notify(sig, os.Interrupt, syscall.SIGQUIT)
	defer signal.Stop(sig)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return exitCode(cmd.Run())
}

// exitCode separates a failed program from one that could not start. A signal
// counts as 255, the code ssh uses for its own errors.
func exitCode(err error) (int, error) {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() < 0 {
			return 255, nil
		}
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 255, err
	}
	return 0, nil
}

// Connect opens a session. Passwords the user typed are returned as pending
// accounts when the login worked.
func (c *Client) Connect(name string, args []string) (code int, typed []*store.Host, err error) {
	db, err := c.Store.Load()
	if err != nil {
		return 255, nil, err
	}
	h := db.Host(name)
	if h == nil {
		return 255, nil, errors.New(i18n.T("没有这台机器：", "No such host: ") + name)
	}
	code, err = foreground(c.ssh(context.Background(), session, append([]string{"--", name}, args...)...))
	if err != nil {
		return code, nil, err
	}
	for _, hop := range append(db.Hops(h), h) {
		account := secret.Pending(hop.ID)
		if !c.Secrets.Has(account) {
			continue
		}
		if code == 255 {
			_ = c.Secrets.Delete(account)
			continue
		}
		typed = append(typed, hop)
	}
	if code != 255 {
		c.Touch(h.ID)
	}
	return code, typed, nil
}

// KeepTyped saves or forgets a password that was typed during Connect.
func (c *Client) KeepTyped(h *store.Host, keep bool) error {
	account := secret.Pending(h.ID)
	pw, err := c.Secrets.Get(account)
	if err != nil {
		return err
	}
	if err := c.Secrets.Delete(account); err != nil || !keep {
		return err
	}
	if err := c.Secrets.Set(h.ID, pw); err != nil {
		return err
	}
	return c.Store.Update(func(db *store.DB) error {
		if cur := db.HostByID(h.ID); cur != nil {
			cur.Auth = store.AuthPassword
		}
		return nil
	})
}

const historyFile = "history.json"

// History maps host IDs to the time of the last successful connection.
func (c *Client) History() map[string]int64 {
	m := map[string]int64{}
	c.paths().ReadState(historyFile, &m)
	return m
}

// Touch records a successful connection.
func (c *Client) Touch(id string) {
	m := c.History()
	m[id] = time.Now().Unix()
	_ = c.paths().WriteState(historyFile, m)
}

// Forget removes everything ssh2 stored about a host outside the config.
func (c *Client) Forget(id string) error {
	m := c.History()
	delete(m, id)
	_ = c.paths().WriteState(historyFile, m)
	return errors.Join(c.Secrets.Delete(id), c.Secrets.Delete(secret.Sudo(id)), c.Secrets.Delete(secret.Pending(id)))
}

// option reads one effective value from ssh -G.
func (c *Client) option(host, key string) string {
	out, err := exec.Command("ssh", append(c.paths().SSHArgs(), "-G", "--", host)...).Output()
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(out), "\n") {
		if k, v, _ := strings.Cut(l, " "); k == key {
			return v
		}
	}
	return ""
}

// knownHosts is the first file in which ssh looks for the key of a host.
func (c *Client) knownHosts(host string) string {
	f, _, _ := strings.Cut(c.option(host, "userknownhostsfile"), " ")
	if rest, ok := strings.CutPrefix(f, "~/"); ok {
		home, _ := os.UserHomeDir()
		f = filepath.Join(home, rest)
	}
	return f
}

// quote makes one word for a POSIX shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// quoteAll makes a command line from words, without changing any of them.
func quoteAll(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = quote(w)
	}
	return strings.Join(q, " ")
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[:min(n, len(lines))], "\n")
}

func errText(format string, a ...any) error { return fmt.Errorf(format, a...) }
