package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/imdake/ssh2/internal/i18n"
)

// ErrNotInstalled means ~/.ssh/config does not include the ssh2 files yet.
var ErrNotInstalled error = notInstalled{}

// notInstalled is a type because the language is not known yet when package
// variables are set.
type notInstalled struct{}

func (notInstalled) Error() string {
	return i18n.T("还没有完成首次设置，请先运行 ssh2 init", "Run ssh2 init first")
}

// keepBackups limits the files in the backup folder.
const keepBackups = 50

// Store reads and changes the host files.
type Store struct{ Paths Paths }

func (s *Store) includeLine() string {
	if s.Paths.Custom {
		return `Include "` + filepath.Join(s.Paths.HostsDir(), "*.conf") + `"`
	}
	return "Include ~/.ssh/ssh2.d/*.conf"
}

// IncludeLine is shown to the user before it is added.
func (s *Store) IncludeLine() string { return s.includeLine() }

// Installed tells whether ssh reads the host files.
func (s *Store) Installed() bool {
	b, err := os.ReadFile(s.Paths.MainConfig())
	if err != nil {
		return false
	}
	want := []string{"~/.ssh/ssh2.d/*.conf", "ssh2.d/*.conf", filepath.Join(s.Paths.HostsDir(), "*.conf")}
	for _, l := range strings.Split(string(b), "\n") {
		key, value := splitOption(l)
		switch strings.ToLower(key) {
		case "host", "match":
			return false // an Include below this line would be conditional
		case "include":
			if slices.Contains(want, value) {
				return true
			}
		}
	}
	return false
}

// Install backs up ~/.ssh/config and adds the Include line at the top.
func (s *Store) Install() error {
	if err := os.MkdirAll(s.Paths.HostsDir(), 0o700); err != nil {
		return err
	}
	if s.Installed() {
		return nil
	}
	path := s.Paths.MainConfig()
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // keep dotfile symlinks working
	}
	mode := os.FileMode(0o600)
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := s.backup("config", old); err != nil {
		return err
	}
	return WriteFile(path, append([]byte("# ssh2\n"+s.includeLine()+"\n\n"), old...), mode)
}

// backup keeps the old content of a file before it changes.
func (s *Store) backup(name string, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	dir := filepath.Join(s.Paths.StateDir, "backup")
	stamp := time.Now().Format("20060102-150405.000000")
	if err := WriteFile(filepath.Join(dir, stamp+"-"+name), b, 0o600); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "*"))
	slices.Sort(old)
	for len(old) > keepBackups {
		os.Remove(old[0])
		old = old[1:]
	}
	return nil
}

// files lists the group files, without the generated one.
func (s *Store) files() []string {
	all, _ := filepath.Glob(filepath.Join(s.Paths.HostsDir(), "*.conf"))
	return slices.DeleteFunc(all, func(f string) bool {
		base := filepath.Base(f)
		return base == localFile || strings.HasPrefix(base, ".")
	})
}

// Load reads all group files. It never changes them.
func (s *Store) Load() (*DB, error) {
	db := &DB{}
	for _, f := range s.files() {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		g, hs := parseFile(filepath.Base(f), string(b))
		db.Groups = append(db.Groups, g)
		db.Hosts = append(db.Hosts, hs...)
	}
	sortGroups(db.Groups)
	return db, nil
}

// Stamp changes whenever a group file changes.
func (s *Store) Stamp() string {
	var b strings.Builder
	for _, f := range s.files() {
		if info, err := os.Stat(f); err == nil {
			fmt.Fprint(&b, f, info.ModTime().UnixNano(), info.Size(), " ")
		}
	}
	return b.String()
}

// Update loads the newest data, applies fn and saves the result. Nothing is
// written when fn fails or ssh rejects the new files.
func (s *Store) Update(fn func(*DB) error) error {
	if !s.Installed() {
		return ErrNotInstalled
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	db, err := s.Load()
	if err != nil {
		return err
	}
	before := map[string]string{}
	for _, f := range s.files() {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		before[filepath.Base(f)] = string(b)
	}
	rendered := map[string]string{} // what ssh2 would have written before fn
	readOnly := map[string]string{}
	for _, g := range db.Groups {
		rendered[fileName(g.Name)] = db.render(g)
		readOnly[fileName(g.Name)] = g.ReadOnly
	}
	if err := fn(db); err != nil {
		return err
	}
	if err := db.validate(); err != nil {
		return err
	}

	next := map[string]string{}
	for _, g := range db.Groups {
		name := fileName(g.Name)
		text := db.render(g)
		if text == rendered[name] {
			next[name] = before[name] // untouched, keep the user's formatting
			continue
		}
		if g.ReadOnly != "" {
			return s.readOnlyError(name, g.ReadOnly)
		}
		if g.Name == Ungrouped && len(db.Members(Ungrouped)) == 0 {
			continue
		}
		if err := s.check(name, text); err != nil {
			return err
		}
		next[name] = text
	}
	for name := range before {
		if _, ok := next[name]; !ok && readOnly[name] != "" {
			return s.readOnlyError(name, readOnly[name])
		}
	}
	// Write before deleting: a host that moves between groups is never lost.
	for name, text := range next {
		if text == before[name] {
			continue
		}
		if err := s.backup(name, []byte(before[name])); err != nil {
			return err
		}
		if err := WriteFile(filepath.Join(s.Paths.HostsDir(), name), []byte(text), 0o600); err != nil {
			return err
		}
	}
	for name, text := range before {
		if _, ok := next[name]; ok {
			continue
		}
		if err := s.backup(name, []byte(text)); err != nil {
			return err
		}
		if err := s.removeOld(name, next); err != nil {
			return err
		}
	}
	return s.writeLocal(db)
}

func (s *Store) readOnlyError(name, why string) error {
	return fmt.Errorf(i18n.T("%s 不能自动修改：%s，请手动编辑", "%s cannot be changed automatically: %s. Edit it by hand"), filepath.Join(s.Paths.HostsDir(), name), why)
}

// removeOld deletes a group file that is no longer used. After a rename from
// lab to Lab, a file system that ignores case has one file under both names,
// which must stay.
func (s *Store) removeOld(name string, next map[string]string) error {
	path := filepath.Join(s.Paths.HostsDir(), name)
	for other := range next {
		if !strings.EqualFold(other, name) {
			continue
		}
		renamed := filepath.Join(s.Paths.HostsDir(), other)
		a, errA := os.Stat(path)
		b, errB := os.Stat(renamed)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return os.Rename(path, renamed)
		}
	}
	return os.Remove(path)
}

// check lets ssh read the new text before it replaces the real file.
func (s *Store) check(name, text string) error {
	f, err := os.CreateTemp("", "ssh2-check-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	f.WriteString(text)
	f.Close()
	return CheckConfig(f.Name(), name)
}

// CheckConfig reports the first problem ssh finds in a config file.
func CheckConfig(path, label string) error {
	var stderr bytes.Buffer
	cmd := exec.Command("ssh", "-G", "-F", path, "ssh2-check")
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.ReplaceAll(strings.TrimSpace(stderr.String()), path, label)
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(i18n.T("ssh 不接受新的配置，没有保存：", "ssh rejected the new config, nothing was saved: ") + msg)
	}
	return nil
}

// writeLocal silences the weak crypto notice for managed hosts, including jump
// hosts. It is a separate file because older ssh versions reject the option,
// and it must not travel to other machines.
func (s *Store) writeLocal(db *DB) error {
	path := filepath.Join(s.Paths.HostsDir(), localFile)
	if len(db.Hosts) == 0 || exec.Command("ssh", "-G", "-F", os.DevNull, "-o", "WarnWeakCrypto=no", "x").Run() != nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	var names []string
	for _, h := range db.Hosts {
		names = append(names, h.Name)
	}
	text := "# Generated by ssh2 for this computer only. Do not edit.\nHost " + strings.Join(names, " ") + "\n  WarnWeakCrypto no\n"
	if old, err := os.ReadFile(path); err == nil && string(old) == text {
		return nil
	}
	return WriteFile(path, []byte(text), 0o600)
}

// Refresh rebuilds the generated file after the group files changed elsewhere.
func (s *Store) Refresh() error {
	db, err := s.Load()
	if err != nil {
		return err
	}
	return s.writeLocal(db)
}

// Locked runs fn while no other ssh2 process can change the host files.
func (s *Store) Locked(fn func() error) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// lock waits for other ssh2 processes. The lock ends with the process, so a
// crash cannot leave it behind.
func (s *Store) lock() (func(), error) {
	if err := os.MkdirAll(s.Paths.StateDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Paths.StateDir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
