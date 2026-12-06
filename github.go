package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Commit خلاصه‌ی یک کامیت برای نمایش در پنل
type Commit struct {
	SHA     string `json:"sha"`
	Short   string `json:"short"`
	Message string `json:"message"`
	Author  string `json:"author"`
	Date    string `json:"date"`
}

type ghCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
			Date string `json:"date"`
		} `json:"author"`
	} `json:"commit"`
}

func (g ghCommit) toCommit() Commit {
	short := g.SHA
	if len(short) > 7 {
		short = short[:7]
	}
	return Commit{SHA: g.SHA, Short: short, Message: strings.TrimSpace(g.Commit.Message), Author: g.Commit.Author.Name, Date: g.Commit.Author.Date}
}

type gitHub struct {
	base   string
	token  string
	client *http.Client
}

func newGitHub(base, token, proxy string) (*gitHub, error) {
	if base == "" {
		base = "https://api.github.com"
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, fmt.Errorf("آدرس پراکسی نامعتبر است: %w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &gitHub{base: strings.TrimRight(base, "/"), token: token, client: &http.Client{Transport: tr, Timeout: 10 * time.Minute}}, nil
}

func (g *gitHub) request(path string, accept string) (*http.Response, error) {
	req, err := http.NewRequest("GET", g.base+path, nil)
	if err != nil {
		return nil, err
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "rovllo-updater/"+version)
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("اتصال به گیت‌هاب برقرار نشد: %w", err)
	}
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		resp.Body.Close()
		return nil, httpError(resp.StatusCode, body)
	}
	return resp, nil
}

type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return e.Msg }

func httpError(code int, body []byte) error {
	var m struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &m)
	switch code {
	case 401:
		return &apiError{code, "توکن گیت‌هاب نامعتبر یا منقضی است (401)"}
	case 403:
		return &apiError{code, "گیت‌هاب دسترسی نداد (403): " + m.Message}
	case 404:
		return &apiError{code, "مخزن یا شاخه پیدا نشد، یا توکن به این مخزن دسترسی ندارد (404)"}
	}
	return &apiError{code, fmt.Sprintf("خطای گیت‌هاب %d: %s", code, m.Message)}
}

func (g *gitHub) getJSON(path string, v any) error {
	resp, err := g.request(path, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

// latest آخرین کامیت شاخه
func (g *gitHub) latest(repo, branch string) (Commit, error) {
	var c ghCommit
	if err := g.getJSON("/repos/"+repo+"/commits/"+url.PathEscape(branch), &c); err != nil {
		return Commit{}, err
	}
	return c.toCommit(), nil
}

// recent چند کامیت آخر شاخه
func (g *gitHub) recent(repo, branch string, n int) ([]Commit, error) {
	var list []ghCommit
	if err := g.getJSON(fmt.Sprintf("/repos/%s/commits?sha=%s&per_page=%d", repo, url.QueryEscape(branch), n), &list); err != nil {
		return nil, err
	}
	out := make([]Commit, 0, len(list))
	for _, c := range list {
		out = append(out, c.toCommit())
	}
	return out, nil
}

// compare کامیت پایه، کامیت‌های جدیدتر (جدیدترین اول) و تعداد فایل‌های تغییرکرده بین دو نسخه
func (g *gitHub) compare(repo, base, head string) (baseInfo Commit, commits []Commit, ahead, files int, err error) {
	var r struct {
		AheadBy    int        `json:"ahead_by"`
		BaseCommit ghCommit   `json:"base_commit"`
		Commits    []ghCommit `json:"commits"`
		Files      []struct{} `json:"files"`
	}
	if err = g.getJSON(fmt.Sprintf("/repos/%s/compare/%s...%s", repo, base, head), &r); err != nil {
		return
	}
	for i := len(r.Commits) - 1; i >= 0; i-- {
		commits = append(commits, r.Commits[i].toCommit())
	}
	return r.BaseCommit.toCommit(), commits, r.AheadBy, len(r.Files), nil
}

// download فایل zip یک نسخه را در مسیر dst ذخیره می‌کند
func (g *gitHub) download(repo, sha, dst string) error {
	resp, err := g.request("/repos/"+repo+"/zipball/"+sha, "application/vnd.github+json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return fmt.Errorf("دانلود نیمه‌کاره ماند: %w", err)
	}
	return f.Close()
}
