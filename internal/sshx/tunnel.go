package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/imdake/ssh2/internal/i18n"
	"github.com/imdake/ssh2/internal/store"
)

// Tunnel kinds follow the ssh flags.
const (
	Local   = "L"
	Remote  = "R"
	Dynamic = "D"
)

// Tunnel is one saved port forward.
type Tunnel struct {
	Name string `toml:"name"`
	Host string `toml:"host"` // host ID, so renaming a host keeps the tunnel
	Kind string `toml:"kind"`
	Spec string `toml:"spec"`
}

const (
	TunnelOff        = "off"
	TunnelConnecting = "connecting"
	TunnelUp         = "up"
	TunnelFailed     = "failed"
)

// TunnelState is written by the supervisor and read by every other process.
type TunnelState struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

type tunnelFile struct {
	Tunnel []Tunnel `toml:"tunnel"`
}

func (c *Client) tunnelPath() string { return filepath.Join(c.paths().HostsDir(), "tunnels.toml") }
func (c *Client) tunnelRun(name, ext string) string {
	return filepath.Join(c.paths().StateDir, "tunnels", name+ext)
}

// Tunnels lists the saved tunnels.
func (c *Client) Tunnels() ([]Tunnel, error) {
	b, err := os.ReadFile(c.tunnelPath())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	ts, err := ParseTunnels(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.tunnelPath(), err)
	}
	return ts, nil
}

// ParseTunnels reads tunnels.toml. The file can come from another computer and
// its values become ssh options, so every entry is checked.
func ParseTunnels(b []byte) ([]Tunnel, error) {
	var f tunnelFile
	if err := toml.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	for i, t := range f.Tunnel {
		t, err := CheckTunnel(t)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", f.Tunnel[i].Name, err)
		}
		f.Tunnel[i] = t
	}
	return f.Tunnel, nil
}

func (c *Client) saveTunnels(ts []Tunnel) error {
	var b bytes.Buffer
	b.WriteString("# Managed by ssh2: ssh2 tunnel add|rm|start|stop\n")
	if err := toml.NewEncoder(&b).Encode(tunnelFile{ts}); err != nil {
		return err
	}
	return store.WriteFile(c.tunnelPath(), b.Bytes(), 0o600)
}

// CheckTunnel validates and normalizes a tunnel. "5432" alone means the same
// port on both sides.
func CheckTunnel(t Tunnel) (Tunnel, error) {
	if err := store.CheckGroup(t.Name); err != nil {
		return t, errors.New(i18n.T("隧道名称不能为空，也不能包含空格、/ 等符号", "Tunnel name is required and cannot contain spaces or /"))
	}
	bad := errors.New(i18n.T("转发格式应为 本地端口:目标主机:目标端口，如 5433:localhost:5432", "Forward must look like port:host:hostport, e.g. 5433:localhost:5432"))
	if err := store.CheckValue("", t.Spec); err != nil || t.Spec == "" {
		return t, bad
	}
	parts := strings.Split(t.Spec, ":")
	switch t.Kind {
	case Dynamic:
		if _, err := store.ParsePort(parts[len(parts)-1]); err != nil || len(parts) > 2 {
			return t, errors.New(i18n.T("SOCKS 代理只需要一个本地端口，如 1080", "A SOCKS proxy needs one local port, e.g. 1080"))
		}
	case Local, Remote:
		if len(parts) == 1 {
			parts = []string{parts[0], "localhost", parts[0]}
		}
		if len(parts) != 3 && len(parts) != 4 {
			return t, bad
		}
		for _, p := range []string{parts[len(parts)-1], parts[len(parts)-3]} {
			if _, err := store.ParsePort(p); err != nil {
				return t, bad
			}
		}
		t.Spec = strings.Join(parts, ":")
	default:
		return t, bad
	}
	return t, nil
}

// AddTunnel saves a tunnel without starting it.
func (c *Client) AddTunnel(t Tunnel) error {
	t, err := CheckTunnel(t)
	if err != nil {
		return err
	}
	ts, err := c.Tunnels()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(ts, func(o Tunnel) bool { return o.Name == t.Name }) {
		return errors.New(i18n.T("隧道已存在：", "Tunnel already exists: ") + t.Name)
	}
	return c.saveTunnels(append(ts, t))
}

// RemoveTunnel stops and deletes a tunnel.
func (c *Client) RemoveTunnel(name string) error {
	ts, err := c.Tunnels()
	if err != nil {
		return err
	}
	if err := c.StopTunnel(name); err != nil {
		return err
	}
	os.Remove(c.tunnelRun(name, ".log"))
	return c.saveTunnels(slices.DeleteFunc(ts, func(t Tunnel) bool { return t.Name == name }))
}

func (c *Client) findTunnel(name string) (Tunnel, error) {
	ts, err := c.Tunnels()
	if err != nil {
		return Tunnel{}, err
	}
	for _, t := range ts {
		if t.Name == name {
			return t, nil
		}
	}
	return Tunnel{}, errors.New(i18n.T("没有这个隧道：", "No such tunnel: ") + name)
}

// holder returns the pid of the running supervisor, or 0. The lock dies with
// the process, so a stale pid file can never hit an unrelated program.
func (c *Client) holder(name string) int {
	f, err := os.Open(c.tunnelRun(name, ".pid"))
	if err != nil {
		return 0
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil {
		return 0
	}
	b := make([]byte, 16)
	n, _ := f.Read(b)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b[:n])))
	return pid
}

func (c *Client) TunnelState(name string) TunnelState {
	st := TunnelState{State: TunnelOff}
	c.paths().ReadState(filepath.Join("tunnels", name+".json"), &st)
	if c.holder(name) == 0 && st.State != TunnelFailed {
		return TunnelState{State: TunnelOff}
	}
	if st.State == TunnelConnecting {
		if _, err := os.Stat(c.tunnelRun(name, ".up")); err == nil {
			st.State = TunnelUp
		}
	}
	return st
}

// StartTunnel starts the supervisor and waits until the tunnel is up or failed.
func (c *Client) StartTunnel(name string) (TunnelState, error) {
	if _, err := c.findTunnel(name); err != nil {
		return TunnelState{}, err
	}
	if c.holder(name) == 0 {
		self, err := os.Executable()
		if err != nil {
			return TunnelState{}, err
		}
		os.Remove(c.tunnelRun(name, ".up"))
		if err := c.setTunnelState(name, TunnelState{State: TunnelConnecting}); err != nil {
			return TunnelState{}, err
		}
		log, err := os.OpenFile(c.tunnelRun(name, ".log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return TunnelState{}, err
		}
		defer log.Close()
		cmd := exec.Command(self, "__tunnel", name)
		cmd.Stdout, cmd.Stderr = log, log
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return TunnelState{}, err
		}
		go cmd.Wait() // reap it if this process stays alive
		time.Sleep(200 * time.Millisecond)
	}
	for range 60 {
		if st := c.TunnelState(name); st.State != TunnelConnecting {
			return st, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return c.TunnelState(name), nil
}

// StopTunnel ends the supervisor, which closes the connection.
func (c *Client) StopTunnel(name string) error {
	if pid := c.holder(name); pid > 1 {
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
			return err
		}
		for range 40 {
			if c.holder(name) == 0 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	for _, ext := range []string{".up", ".json"} {
		if err := os.Remove(c.tunnelRun(name, ext)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (c *Client) setTunnelState(name string, st TunnelState) error {
	return c.paths().WriteState(filepath.Join("tunnels", name+".json"), st)
}

// SuperviseTunnel keeps one tunnel alive until it is stopped. Problems that a
// retry cannot solve end it, so a wrong password is never sent repeatedly.
func (c *Client) SuperviseTunnel(name string) error {
	t, err := c.findTunnel(name)
	if err != nil {
		return err
	}
	pid, err := os.OpenFile(c.tunnelRun(name, ".pid"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer pid.Close()
	if syscall.Flock(int(pid.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil // already running
	}
	pid.Truncate(0)
	fmt.Fprintln(pid, os.Getpid())

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	up := c.tunnelRun(name, ".up")
	defer os.Remove(up)
	wait := time.Second
	for ctx.Err() == nil {
		os.Remove(up)
		_ = c.setTunnelState(name, TunnelState{State: TunnelConnecting})
		db, err := c.Store.Load()
		if err != nil {
			return err
		}
		h := db.HostByID(t.Host)
		if h == nil {
			return c.setTunnelState(name, TunnelState{TunnelFailed, i18n.T("机器已不存在：", "Host no longer exists: ") + t.Host})
		}
		var out bytes.Buffer
		marker := strings.ReplaceAll(": > "+quote(up), "%", "%%")
		cmd := c.ssh(ctx, batch, "-N", "-T", "-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
			"-o", "PermitLocalCommand=yes", "-o", "LocalCommand="+marker, "-"+t.Kind, t.Spec, "--", h.Name)
		cmd.Stderr = &out
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		start := time.Now()
		_ = cmd.Run()
		if ctx.Err() != nil {
			return nil
		}
		msg := out.String()
		fmt.Println(time.Now().Format(time.DateTime), strings.TrimSpace(msg))
		_, statErr := os.Stat(up)
		wasUp := statErr == nil
		for _, fatal := range []string{"Permission denied", "Host key verification failed", "Address already in use", "cannot listen to port", "no matching", "Bad ", "remote port forwarding failed", "Could not request local forwarding"} {
			if strings.Contains(msg, fatal) && !(wasUp && time.Since(start) > time.Minute) {
				return c.setTunnelState(name, TunnelState{TunnelFailed, firstLines(msg, 2)})
			}
		}
		if time.Since(start) > time.Minute {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
	return nil
}
