package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// agent همه‌ی کارهای یک پروژه را انجام می‌دهد
type agent struct {
	c  *Config
	p  *Project
	st *State
}

func newAgent(c *Config, p *Project) *agent {
	return &agent{c: c, p: p, st: loadState(c.stateDir(p))}
}

func (a *agent) logf(format string, args ...any) {
	line := fmt.Sprintf("%s [%s] %s", time.Now().Format("2006-01-02 15:04:05"), a.p.Name, fmt.Sprintf(format, args...))
	fmt.Println(line)
	sd := a.c.stateDir(a.p)
	_ = os.MkdirAll(sd, 0o755)
	lp := filepath.Join(sd, "updater.log")
	if fi, err := os.Stat(lp); err == nil && fi.Size() > 1<<20 {
		_ = os.Rename(lp, lp+".1")
	}
	if f, err := os.OpenFile(lp, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		f.WriteString(line + "\n")
		f.Close()
	}
}

func (a *agent) save() {
	sd := a.c.stateDir(a.p)
	if err := saveState(sd, a.st); err != nil {
		a.logf("ذخیره‌ی وضعیت ناموفق بود: %v", err)
	}
	if err := publishStatus(a.c, a.p, a.st); err != nil {
		a.logf("نوشتن status.json ناموفق بود: %v", err)
	}
}

func (a *agent) setPhase(ph string) {
	a.st.Phase = ph
	a.save()
}

func (a *agent) github() (*gitHub, error) {
	return newGitHub(a.c.APIBase, a.p.Token, a.c.Proxy)
}

// check مقایسه‌ی نسخه‌ی نصب‌شده با گیت‌هاب
func (a *agent) check() error {
	gh, err := a.github()
	if err != nil {
		return err
	}
	a.setPhase("checking")
	defer a.setPhase("idle")
	st := a.st
	st.LastCheck = time.Now()
	latest, err := gh.latest(a.p.Repo, a.p.Branch)
	if err != nil {
		st.LastError = err.Error()
		return err
	}
	st.Latest = &latest
	st.LastError = ""
	switch {
	case st.Current == latest.SHA:
		st.CurrentInfo, st.Pending, st.Behind, st.FilesChanged = &latest, nil, 0, 0
	case st.Current == "":
		st.Pending, _ = gh.recent(a.p.Repo, a.p.Branch, 10)
		st.Behind, st.FilesChanged = -1, 0
	default:
		base, commits, ahead, files, cerr := gh.compare(a.p.Repo, st.Current, latest.SHA)
		if cerr != nil {
			// نسخه‌ی نصب‌شده در گیت‌هاب پیدا نشد (مثلاً بعد از force push)
			st.Pending, _ = gh.recent(a.p.Repo, a.p.Branch, 10)
			st.Behind, st.FilesChanged = -1, 0
		} else {
			if base.SHA == st.Current {
				st.CurrentInfo = &base
			}
			if len(commits) > 30 {
				commits = commits[:30]
			}
			st.Pending, st.Behind, st.FilesChanged = commits, ahead, files
		}
	}
	if st.updateAvailable() {
		st.LastResult = fmt.Sprintf("نسخه‌ی جدید %s موجود است", latest.Short)
	} else {
		st.LastResult = "به‌روز است"
	}
	a.logf("بررسی: %s", st.LastResult)
	return nil
}

// apply نصب نسخه‌ی sha (یا آخرین نسخه اگر خالی باشد)
func (a *agent) apply(sha string) (string, error) {
	lk, err := acquireLock(a.c.stateDir(a.p))
	if err != nil {
		return "", err
	}
	defer lk.release()
	gh, err := a.github()
	if err != nil {
		return "", err
	}
	var target Commit
	if sha == "" {
		target, err = gh.latest(a.p.Repo, a.p.Branch)
	} else {
		target, err = gh.latest(a.p.Repo, sha) // /commits/{ref} هم با sha کار می‌کند
	}
	if err != nil {
		a.st.LastError = err.Error()
		a.save()
		return "", err
	}
	if target.SHA == a.st.Current {
		return "از قبل روی همین نسخه است", nil
	}
	a.setPhase("applying")
	defer a.setPhase("idle")
	a.logf("شروع نصب %s", target.Short)
	res, err := deploy(a.c, a.p, gh, a.st, target, a.logf)
	if err != nil {
		a.st.LastError = err.Error()
		a.logf("نصب ناموفق: %v", err)
		return "", err
	}
	msg := fmt.Sprintf("نسخه‌ی %s نصب شد: %s", target.Short, res)
	a.st.LastError = ""
	if res.AfterErr != nil {
		a.st.LastError = res.AfterErr.Error()
	}
	a.st.LastResult = msg
	a.logf("%s", msg)
	_ = a.check() // به‌روزرسانی فهرست کامیت‌های باقی‌مانده
	if res.AfterErr != nil {
		return msg, res.AfterErr
	}
	return msg, nil
}

func (a *agent) rollback() (string, error) {
	lk, err := acquireLock(a.c.stateDir(a.p))
	if err != nil {
		return "", err
	}
	defer lk.release()
	a.setPhase("rolling_back")
	defer a.setPhase("idle")
	msg, err := rollback(a.c, a.p, a.st, a.logf)
	if err != nil {
		a.st.LastError = err.Error()
		a.logf("بازگشت: %v", err)
	} else {
		a.st.LastError, a.st.LastResult = "", msg
		a.logf("%s", msg)
	}
	_ = a.check()
	return msg, err
}

func (a *agent) handle(r *Request) {
	log := &ActionLog{Action: r.Action, By: r.By, At: time.Now()}
	var msg string
	var err error
	switch r.Action {
	case "check":
		err = a.check()
		msg = a.st.LastResult
	case "apply":
		msg, err = a.apply(r.SHA)
	case "rollback":
		msg, err = a.rollback()
	default:
		err = fmt.Errorf("درخواست ناشناخته: %q", r.Action)
	}
	log.OK = err == nil
	log.Result = msg
	if err != nil {
		log.Result = err.Error()
	}
	a.st.LastAction = log
	a.logf("درخواست %s از طرف %q: %s", r.Action, r.By, log.Result)
	a.save()
}

// tick یک دور کامل: درخواست پنل، بررسی دوره‌ای، نصب خودکار. خروجی: آیا وضعیت عوض شد
func (a *agent) tick() bool {
	ensureBridge(a.p, a.logf)
	req, err := takeRequest(a.p)
	if err != nil {
		a.logf("%v", err)
	}
	if req != nil {
		a.handle(req)
		return true
	}
	iv := time.Duration(a.c.CheckIntervalMinutes) * time.Minute
	if iv > 0 && time.Since(a.st.LastCheck) >= iv {
		if err := a.check(); err != nil {
			a.logf("بررسی ناموفق: %v", err)
		}
		if a.p.AutoApply && a.st.updateAvailable() && a.st.LastError == "" {
			if _, err := a.apply(a.st.Latest.SHA); err != nil && !errors.Is(err, errBusy) {
				a.logf("نصب خودکار ناموفق: %v", err)
			}
		}
		return true
	}
	return false
}

// runCommands دستورهای before/after را در پوشه‌ی پروژه اجرا می‌کند
func runCommands(cmds []string, dir string, logf func(string, ...any)) error {
	for _, s := range cmds {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		cmd := shellCommand(ctx, s)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		cancel()
		o := strings.TrimSpace(string(out))
		if len(o) > 1500 {
			o = "…" + o[len(o)-1500:]
		}
		logf("اجرای «%s»: %s", s, o)
		if err != nil {
			return fmt.Errorf("دستور «%s» خطا داد (%v): %s", s, err, o)
		}
	}
	return nil
}
