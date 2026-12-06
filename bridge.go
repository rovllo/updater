package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// پوشه‌ی تبادل (bridge) تنها راه ارتباط پنل سایت با عامل است:
//   status.json  ← عامل می‌نویسد، پنل می‌خواند
//   request.json ← پنل می‌نویسد، عامل می‌خواند و پاک می‌کند
// توکن، پشتیبان‌ها و فهرست فایل‌ها هرگز در این پوشه قرار نمی‌گیرند.

// Request درخواست پنل
type Request struct {
	Action string `json:"action"` // check | apply | rollback
	SHA    string `json:"sha"`    // برای apply: نسخه‌ای که مدیر دیده و تأیید کرده
	By     string `json:"by"`
	At     string `json:"at"`
}

// Status چیزی که پنل نمایش می‌دهد
type Status struct {
	Agent           string     `json:"agent_version"`
	Project         string     `json:"project"`
	Repo            string     `json:"repo"`
	Branch          string     `json:"branch"`
	Phase           string     `json:"phase"` // idle | checking | applying | rolling_back
	Current         *Commit    `json:"current"`
	Latest          *Commit    `json:"latest"`
	UpdateAvailable bool       `json:"update_available"`
	Behind          int        `json:"behind"`
	FilesChanged    int        `json:"files_changed"`
	Pending         []Commit   `json:"pending"`
	LastCheck       string     `json:"last_check"`
	LastApply       string     `json:"last_apply"`
	LastError       string     `json:"last_error"`
	LastResult      string     `json:"last_result"`
	LastAction      *ActionLog `json:"last_action"`
	CanRollback     bool       `json:"can_rollback"`
	RollbackTo      string     `json:"rollback_to"`
	AutoApply       bool       `json:"auto_apply"`
	UpdatedAt       string     `json:"updated_at"`
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func buildStatus(c *Config, p *Project, st *State) *Status {
	s := &Status{
		Agent: version, Project: p.Name, Repo: p.Repo, Branch: p.Branch,
		Phase: st.Phase, Latest: st.Latest, UpdateAvailable: st.updateAvailable(),
		Behind: st.Behind, FilesChanged: st.FilesChanged, Pending: st.Pending,
		LastCheck: ts(st.LastCheck), LastApply: ts(st.LastApply),
		LastError: st.LastError, LastResult: st.LastResult, LastAction: st.LastAction,
		AutoApply: p.AutoApply, UpdatedAt: ts(time.Now()),
	}
	if s.Pending == nil {
		s.Pending = []Commit{}
	}
	if st.CurrentInfo != nil {
		s.Current = st.CurrentInfo
	} else if st.Current != "" {
		s.Current = &Commit{SHA: st.Current, Short: shortSHA(st.Current)}
	}
	if b := listBackups(c.stateDir(p)); len(b) > 0 {
		s.CanRollback = true
		name := strings.TrimSuffix(filepath.Base(b[len(b)-1]), ".zip")
		if i := strings.LastIndexByte(name, '-'); i > 0 {
			s.RollbackTo = name[i+1:]
		}
	}
	return s
}

// ensureBridge پوشه‌ی تبادل را می‌سازد و دسترسی مستقیم وب به آن را می‌بندد
func ensureBridge(p *Project, logf func(string, ...any)) {
	fresh := !exists(p.BridgeDir)
	if err := os.MkdirAll(p.BridgeDir, 0o755); err != nil {
		logf("ساخت پوشه‌ی تبادل ناموفق بود: %v", err)
		return
	}
	guards := map[string]string{
		"web.config": `<?xml version="1.0" encoding="UTF-8"?>
<configuration>
  <system.webServer>
    <security>
      <requestFiltering>
        <fileExtensions allowUnlisted="false" />
      </requestFiltering>
    </security>
  </system.webServer>
</configuration>
`,
		".htaccess":  "Require all denied\nDeny from all\n",
		"index.html": "",
	}
	for name, body := range guards {
		fp := filepath.Join(p.BridgeDir, name)
		if !exists(fp) {
			_ = os.WriteFile(fp, []byte(body), 0o644)
		}
	}
	if fresh && p.BridgeGrant != "" {
		if err := grantBridge(p.BridgeDir, p.BridgeGrant); err != nil {
			logf("دادن دسترسی پوشه‌ی تبادل به %s ناموفق بود: %v", p.BridgeGrant, err)
		}
	}
}

func publishStatus(c *Config, p *Project, st *State) error {
	return writeJSONAtomic(filepath.Join(p.BridgeDir, "status.json"), buildStatus(c, p, st))
}

// takeRequest درخواست پنل را برمی‌دارد (و پاک می‌کند تا دوباره اجرا نشود)
func takeRequest(p *Project) (*Request, error) {
	fp := filepath.Join(p.BridgeDir, "request.json")
	b, err := os.ReadFile(fp)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	os.Remove(fp)
	var r Request
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, errors.New("request.json معتبر نیست")
	}
	r.Action = strings.ToLower(strings.TrimSpace(r.Action))
	if r.At != "" {
		if t, err := time.Parse(time.RFC3339, r.At); err == nil && time.Since(t) > 24*time.Hour {
			return nil, nil // درخواست کهنه
		}
	}
	return &r, nil
}
