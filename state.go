package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

var errBusy = errors.New("عملیات دیگری روی این پروژه در حال انجام است")

// ActionLog آخرین درخواستی که از پنل یا خط فرمان رسیده
type ActionLog struct {
	Action string    `json:"action"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	OK     bool      `json:"ok"`
	Result string    `json:"result"`
}

// State وضعیت داخلی هر پروژه (در state_dir، دور از دسترس وب)
type State struct {
	Current      string     `json:"current"`
	CurrentInfo  *Commit    `json:"current_info,omitempty"`
	Latest       *Commit    `json:"latest,omitempty"`
	Pending      []Commit   `json:"pending"`
	Behind       int        `json:"behind"` // -1 = نامشخص
	FilesChanged int        `json:"files_changed"`
	LastCheck    time.Time  `json:"last_check"`
	LastApply    time.Time  `json:"last_apply"`
	LastError    string     `json:"last_error"`
	LastResult   string     `json:"last_result"`
	LastAction   *ActionLog `json:"last_action,omitempty"`
	Phase        string     `json:"phase"`
}

func (s *State) updateAvailable() bool {
	return s.Latest != nil && s.Latest.SHA != "" && s.Latest.SHA != s.Current
}

func loadState(dir string) *State {
	st := &State{Phase: "idle"}
	if b, err := os.ReadFile(filepath.Join(dir, "state.json")); err == nil {
		_ = json.Unmarshal(b, st)
	}
	if st.Phase == "" || st.Phase == "applying" || st.Phase == "checking" || st.Phase == "rolling_back" {
		st.Phase = "idle" // اگر فرایند قبلی وسط کار متوقف شده باشد
	}
	return st
}

func saveState(dir string, st *State) error {
	return writeJSONAtomic(filepath.Join(dir, "state.json"), st)
}

func loadManifest(dir string) []string {
	var m []string
	if b, err := os.ReadFile(filepath.Join(dir, "manifest.json")); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func saveManifest(dir string, m []string) error {
	if m == nil {
		err := os.Remove(filepath.Join(dir, "manifest.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return writeJSONAtomic(filepath.Join(dir, "manifest.json"), m)
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return renameRetry(tmp, path)
}

// renameRetry روی ویندوز اگر فایل لحظه‌ای توسط وب‌سرور باز باشد، چند بار دوباره تلاش می‌کند
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 15; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	os.Remove(from)
	return err
}

type fileLock struct{ path string }

func acquireLock(dir string) (*fileLock, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "lock")
	for i := 0; i < 2; i++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.WriteString(time.Now().Format(time.RFC3339))
			f.Close()
			return &fileLock{p}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if fi, e := os.Stat(p); e == nil && time.Since(fi.ModTime()) > 2*time.Hour {
			os.Remove(p) // قفل جامانده از فرایندی که از کار افتاده
			continue
		}
		return nil, errBusy
	}
	return nil, errBusy
}

func (l *fileLock) release() { os.Remove(l.path) }
