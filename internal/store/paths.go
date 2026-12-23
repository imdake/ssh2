package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Paths locates everything ssh2 reads or writes. SSH2_HOME moves all of it to
// another folder, which the tests use to stay away from the real ~/.ssh.
type Paths struct {
	SSHDir, ConfigDir, StateDir string
	Custom                      bool
}

// DefaultPaths follows SSH2_HOME first, then the XDG variables.
func DefaultPaths() (Paths, error) {
	home, custom := os.Getenv("SSH2_HOME"), true
	if home == "" {
		custom = false
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return Paths{}, err
		}
	}
	p := Paths{
		SSHDir:    filepath.Join(home, ".ssh"),
		ConfigDir: filepath.Join(home, ".config", "ssh2"),
		StateDir:  filepath.Join(home, ".local", "state", "ssh2"),
		Custom:    custom,
	}
	if !custom {
		if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
			p.ConfigDir = filepath.Join(d, "ssh2")
		}
		if d := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(d) {
			p.StateDir = filepath.Join(d, "ssh2")
		}
	}
	return p, nil
}

func (p Paths) HostsDir() string   { return filepath.Join(p.SSHDir, "ssh2.d") }
func (p Paths) MainConfig() string { return filepath.Join(p.SSHDir, "config") }
func (p Paths) ThemeFile() string  { return filepath.Join(p.ConfigDir, "theme.toml") }
func (p Paths) PluginDir() string  { return filepath.Join(p.ConfigDir, "plugins") }

// SSHArgs goes in front of every ssh argument list.
func (p Paths) SSHArgs() []string {
	if p.Custom {
		return []string{"-F", p.MainConfig()}
	}
	return nil
}

// ReadState fills v from a small JSON file in the state folder. A missing or
// damaged file leaves v unchanged: nothing in there is irreplaceable.
func (p Paths) ReadState(name string, v any) {
	if b, err := os.ReadFile(filepath.Join(p.StateDir, name)); err == nil {
		_ = json.Unmarshal(b, v)
	}
}

// WriteState saves v for ReadState.
func (p Paths) WriteState(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(filepath.Join(p.StateDir, name), b, 0o600)
}

// WriteFile replaces a file in one step, so readers never see half of it.
func WriteFile(path string, b []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".ssh2-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
