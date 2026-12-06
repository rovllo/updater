// updater — عامل به‌روزرسانی خودکار سایت‌ها و سرویس‌ها از گیت‌هاب
// یک فایل اجرایی بدون وابستگی؛ روی ویندوز و لینوکس کار می‌کند و با هر زبانی (PHP، Node، Python، ...) سازگار است.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"
)

const version = "1.0.0"

const usage = `updater %s — به‌روزرسانی سایت‌ها و سرویس‌ها از گیت‌هاب

استفاده:
  updater [-c updater.json] <فرمان> [پروژه] [گزینه‌ها]

فرمان‌ها:
  watch [-every 5s]      همیشه در حال اجرا؛ درخواست‌های پنل را چند ثانیه‌ای پاسخ می‌دهد (پیشنهادی)
  run                    یک دور اجرا و خروج (برای زمان‌بند هر دقیقه)
  check   [پروژه]        بررسی نسخه‌ی جدید
  apply   <پروژه> [-sha X]  نصب آخرین نسخه یا نسخه‌ی مشخص
  rollback <پروژه>       بازگشت به نسخه‌ی قبلی
  status  [پروژه]        نمایش وضعیت به صورت JSON
  version                نمایش نسخه

اگر -c داده نشود، updater.json کنار فایل اجرایی خوانده می‌شود.
`

func main() {
	cfgPath := flag.String("c", "", "مسیر updater.json")
	flag.Usage = func() { fmt.Fprintf(os.Stderr, usage, version) }
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	cmd, rest := args[0], args[1:]
	if cmd == "version" {
		fmt.Println(version)
		return
	}
	if cmd == "help" || cmd == "-h" {
		flag.Usage()
		return
	}

	path := *cfgPath
	if path == "" {
		path = os.Getenv("UPDATER_CONFIG")
	}
	if path == "" {
		exe, _ := os.Executable()
		path = filepath.Join(filepath.Dir(exe), "updater.json")
	}
	c, err := loadConfig(path)
	if err != nil {
		fail(err)
	}

	switch cmd {
	case "run":
		for _, p := range c.Projects {
			a := newAgent(c, p)
			a.tick()
			a.save()
		}
	case "watch":
		fs := flag.NewFlagSet("watch", flag.ExitOnError)
		every := fs.Duration("every", 5*time.Second, "فاصله‌ی بررسی درخواست‌های پنل")
		fs.Parse(rest)
		watch(c, *every)
	case "check":
		for _, p := range pick(c, rest, false) {
			a := newAgent(c, p)
			ensureBridge(p, a.logf)
			if err := a.check(); err != nil {
				fmt.Fprintln(os.Stderr, p.Name+":", err)
			}
		}
	case "apply":
		ps := pick(c, rest, true)
		fs := flag.NewFlagSet("apply", flag.ExitOnError)
		sha := fs.String("sha", "", "نسخه‌ی مشخص")
		fs.Parse(rest[1:])
		a := newAgent(c, ps[0])
		ensureBridge(ps[0], a.logf)
		a.st.LastAction = &ActionLog{Action: "apply", By: "cli", At: time.Now()}
		msg, err := a.apply(*sha)
		report(a, msg, err)
	case "rollback":
		ps := pick(c, rest, true)
		a := newAgent(c, ps[0])
		ensureBridge(ps[0], a.logf)
		a.st.LastAction = &ActionLog{Action: "rollback", By: "cli", At: time.Now()}
		msg, err := a.rollback()
		report(a, msg, err)
	case "status":
		var out []*Status
		for _, p := range pick(c, rest, false) {
			out = append(out, buildStatus(c, p, newAgent(c, p).st))
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func watch(c *Config, every time.Duration) {
	fmt.Printf("updater %s در حال اجرا (%d پروژه، هر %s)\n", version, len(c.Projects), every)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	agents := map[string]*agent{}
	beat := map[string]time.Time{}
	for {
		for _, p := range c.Projects {
			a := agents[p.Name]
			if a == nil {
				a = newAgent(c, p)
				agents[p.Name] = a
			}
			changed := a.tick()
			// ضربان: پنل از updated_at می‌فهمد عامل روشن است
			if changed || time.Since(beat[p.Name]) > 30*time.Second {
				a.save()
				beat[p.Name] = time.Now()
			}
		}
		select {
		case <-stop:
			fmt.Println("توقف")
			return
		case <-time.After(every):
		}
	}
}

func pick(c *Config, rest []string, required bool) []*Project {
	if len(rest) > 0 && rest[0] != "" && rest[0][0] != '-' {
		p, err := c.project(rest[0])
		if err != nil {
			fail(err)
		}
		return []*Project{p}
	}
	if required {
		fail(fmt.Errorf("نام پروژه را بنویسید"))
	}
	return c.Projects
}

func report(a *agent, msg string, err error) {
	if a.st.LastAction != nil {
		a.st.LastAction.OK = err == nil
		a.st.LastAction.Result = msg
		if err != nil {
			a.st.LastAction.Result = err.Error()
		}
	}
	a.save()
	if err != nil {
		fail(err)
	}
	fmt.Println(msg)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "خطا:", err)
	os.Exit(1)
}
