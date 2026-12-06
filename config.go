package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config تنظیمات کلی عامل به‌روزرسانی (فایل updater.json)
type Config struct {
	GitHubToken          string     `json:"github_token"`
	APIBase              string     `json:"api_base"`               // برای GitHub Enterprise؛ پیش‌فرض https://api.github.com
	Proxy                string     `json:"proxy"`                  // مثلاً http://127.0.0.1:8080 (خالی = تنظیمات سیستم)
	CheckIntervalMinutes int        `json:"check_interval_minutes"` // فاصله‌ی بررسی خودکار؛ ۰ = فقط وقتی پنل درخواست کند
	KeepBackups          int        `json:"keep_backups"`           // تعداد نسخه‌های پشتیبان نگه‌داشته‌شده برای بازگشت
	StateDir             string     `json:"state_dir"`              // محل نگه‌داری پشتیبان‌ها و وضعیت داخلی (بیرون از پوشه‌ی سایت)
	Projects             []*Project `json:"projects"`

	path string
}

// Project یک سایت یا سرویس که از یک مخزن گیت‌هاب به‌روز می‌شود
type Project struct {
	Name        string   `json:"name"`
	Repo        string   `json:"repo"`         // owner/name
	Branch      string   `json:"branch"`       // پیش‌فرض main
	Path        string   `json:"path"`         // پوشه‌ی نصب روی سرور
	Token       string   `json:"token"`        // اختیاری؛ اگر خالی باشد github_token کلی
	Keep        []string `json:"keep"`         // مسیرهایی که هرگز بازنویسی یا حذف نمی‌شوند (config.php ، uploads/ ، *.log)
	Before      []string `json:"before"`       // دستورهای پیش از اعمال نسخه‌ی جدید
	After       []string `json:"after"`        // دستورهای پس از اعمال (مهاجرت دیتابیس، ری‌استارت سرویس و ...)
	AutoApply   bool     `json:"auto_apply"`   // بدون تأیید مدیر به‌روز شود (برای سرویس‌های بدون پنل)
	BridgeDir   string   `json:"bridge_dir"`   // پوشه‌ی تبادل با پنل؛ پیش‌فرض <path>/.updater
	BridgeGrant string   `json:"bridge_grant"` // کاربر/گروه وب‌سرور که باید در پوشه‌ی تبادل بنویسد (IIS_IUSRS یا www-data)
}

func loadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("خواندن تنظیمات %s: %w", path, err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("فایل تنظیمات JSON معتبر نیست: %w", err)
	}
	c.path = path
	if c.KeepBackups <= 0 {
		c.KeepBackups = 3
	}
	if c.StateDir == "" {
		c.StateDir = filepath.Join(filepath.Dir(path), "state")
	} else if !filepath.IsAbs(c.StateDir) {
		c.StateDir = filepath.Join(filepath.Dir(path), c.StateDir)
	}
	seen := map[string]bool{}
	for _, p := range c.Projects {
		if p.Name == "" || p.Repo == "" || p.Path == "" {
			return nil, errors.New("هر پروژه باید name و repo و path داشته باشد")
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("نام پروژه‌ی تکراری: %s", p.Name)
		}
		seen[p.Name] = true
		if strings.Count(p.Repo, "/") != 1 {
			return nil, fmt.Errorf("repo باید به شکل owner/name باشد: %s", p.Repo)
		}
		if p.Branch == "" {
			p.Branch = "main"
		}
		if p.BridgeDir == "" {
			p.BridgeDir = filepath.Join(p.Path, ".updater")
		}
		if p.Token == "" {
			p.Token = c.GitHubToken
		}
	}
	return &c, nil
}

func (c *Config) project(name string) (*Project, error) {
	for _, p := range c.Projects {
		if p.Name == name {
			return p, nil
		}
	}
	return nil, fmt.Errorf("پروژه‌ای با نام %q در تنظیمات نیست", name)
}

func (c *Config) stateDir(p *Project) string {
	return filepath.Join(c.StateDir, p.Name)
}
