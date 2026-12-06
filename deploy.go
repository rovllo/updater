package main

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ---------- مسیرها و فهرست نگه‌داشتنی‌ها ----------

// releaseRel پوشه‌ی بالایی zip گیت‌هاب را حذف می‌کند و مسیرهای خطرناک را رد می‌کند
func releaseRel(name string) (string, bool) {
	i := strings.IndexByte(name, '/')
	if i < 0 {
		return "", false
	}
	rel := name[i+1:]
	if rel == "" || strings.HasSuffix(rel, "/") {
		return "", false
	}
	rel = path.Clean(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) || strings.Contains(rel, ":") {
		return "", false
	}
	return rel, true
}

func fold(s string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(s)
	}
	return s
}

// isKept مسیرهایی که نباید بازنویسی یا حذف شوند
func isKept(rel string, p *Project) bool {
	r := fold(rel)
	always := []string{".git/", ".updater/"}
	if br, err := filepath.Rel(p.Path, p.BridgeDir); err == nil && !strings.HasPrefix(br, "..") {
		always = append(always, filepath.ToSlash(br)+"/")
	}
	for _, a := range always {
		if strings.HasPrefix(r, fold(a)) {
			return true
		}
	}
	for _, k := range p.Keep {
		k = fold(strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(k), "\\", "/"), "/"))
		if k == "" {
			continue
		}
		if strings.HasSuffix(k, "/") {
			if strings.HasPrefix(r, k) {
				return true
			}
			continue
		}
		if strings.ContainsAny(k, "*?[") {
			if ok, _ := path.Match(k, r); ok {
				return true
			}
			if !strings.Contains(k, "/") {
				if ok, _ := path.Match(k, path.Base(r)); ok {
					return true
				}
			}
			continue
		}
		if r == k || strings.HasPrefix(r, k+"/") {
			return true
		}
	}
	return false
}

func diskPath(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(rel))
}

// sameAsZip با اندازه و CRC32 ثبت‌شده در zip مقایسه می‌کند؛ فایل‌های بدون تغییر دوباره نوشته نمی‌شوند
func sameAsZip(target string, f *zip.File) bool {
	fi, err := os.Stat(target)
	if err != nil || fi.IsDir() || uint64(fi.Size()) != f.UncompressedSize64 {
		return false
	}
	h, err := os.Open(target)
	if err != nil {
		return false
	}
	defer h.Close()
	c := crc32.NewIEEE()
	if _, err := io.Copy(c, h); err != nil {
		return false
	}
	return c.Sum32() == f.CRC32
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// ---------- نوشتن و حذف ----------

func writeFileAtomic(target string, r io.Reader, exec bool) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	tmp := target + ".upd-tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return renameRetry(tmp, target)
}

func writeZipEntry(f *zip.File, target string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return writeFileAtomic(target, rc, f.Mode()&0o111 != 0)
}

// removeFile فایل را حذف و پوشه‌های خالی‌شده را تا ریشه پاک می‌کند
func removeFile(root, rel string) error {
	p := diskPath(root, rel)
	var err error
	for i := 0; i < 10; i++ {
		err = os.Remove(p)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			err = nil
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	rootAbs, _ := filepath.Abs(root)
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		abs, _ := filepath.Abs(d)
		if len(abs) <= len(rootAbs) || os.Remove(d) != nil {
			break
		}
	}
	return nil
}

// ---------- نسخه‌ی پشتیبان ----------

type backupMeta struct {
	From     string    `json:"from"`
	FromInfo *Commit   `json:"from_info,omitempty"`
	To       string    `json:"to"`
	At       time.Time `json:"at"`
	Added    []string  `json:"added"`    // فایل‌هایی که نسخه‌ی جدید اضافه کرد (در بازگشت حذف می‌شوند)
	Manifest []string  `json:"manifest"` // فهرست فایل‌های نسخه‌ی قبلی
}

func writeBackup(dst, root string, files []string, meta backupMeta) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(bufio.NewWriter(out))
	fail := func(e error) error { zw.Close(); out.Close(); os.Remove(tmp); return e }
	for _, rel := range files {
		src, err := os.Open(diskPath(root, rel))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fail(err)
		}
		fi, _ := src.Stat()
		hdr := &zip.FileHeader{Name: "files/" + rel, Method: zip.Deflate}
		hdr.SetMode(fi.Mode())
		w, err := zw.CreateHeader(hdr)
		if err == nil {
			_, err = io.Copy(w, src)
		}
		src.Close()
		if err != nil {
			return fail(err)
		}
	}
	w, err := zw.Create("meta.json")
	if err != nil {
		return fail(err)
	}
	if err := json.NewEncoder(w).Encode(meta); err != nil {
		return fail(err)
	}
	if err := zw.Close(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	// bufio باید پیش از بستن فایل خالی شود
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return renameRetry(tmp, dst)
}

// restoreBackup فایل‌های پشتیبان را برمی‌گرداند و فایل‌های اضافه‌شده را حذف می‌کند
func restoreBackup(src, root string) (*backupMeta, error) {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, fmt.Errorf("باز کردن نسخه‌ی پشتیبان: %w", err)
	}
	defer zr.Close()
	var meta backupMeta
	var errs []string
	for _, f := range zr.File {
		if f.Name == "meta.json" {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			err = json.NewDecoder(rc).Decode(&meta)
			rc.Close()
			if err != nil {
				return nil, err
			}
		}
	}
	for _, f := range zr.File {
		rel, ok := strings.CutPrefix(f.Name, "files/")
		if !ok || rel == "" {
			continue
		}
		if err := writeZipEntry(f, diskPath(root, rel)); err != nil {
			errs = append(errs, rel+": "+err.Error())
		}
	}
	for _, rel := range meta.Added {
		if err := removeFile(root, rel); err != nil {
			errs = append(errs, rel+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return &meta, fmt.Errorf("بازگردانی چند فایل ناموفق بود:\n%s", strings.Join(errs, "\n"))
	}
	return &meta, nil
}

func listBackups(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "backups", "*.zip"))
	sort.Strings(m)
	return m
}

func pruneBackups(dir string, keep int) {
	b := listBackups(dir)
	for len(b) > keep {
		os.Remove(b[0])
		b = b[1:]
	}
}

// ---------- اعمال یک نسخه ----------

type applyResult struct {
	Written, Removed, Unchanged int
	AfterErr                    error
}

func (r applyResult) String() string {
	s := fmt.Sprintf("%d فایل نوشته شد، %d فایل حذف شد، %d فایل بدون تغییر", r.Written, r.Removed, r.Unchanged)
	if r.AfterErr != nil {
		s += " — دستور پس از نصب خطا داد"
	}
	return s
}

func deploy(c *Config, p *Project, gh *gitHub, st *State, target Commit, logf func(string, ...any)) (applyResult, error) {
	var res applyResult
	sd := c.stateDir(p)

	tmpDir := filepath.Join(sd, "tmp")
	os.RemoveAll(tmpDir)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return res, err
	}
	defer os.RemoveAll(tmpDir)
	zipPath := filepath.Join(tmpDir, target.SHA+".zip")
	logf("دانلود نسخه‌ی %s", target.Short)
	if err := gh.download(p.Repo, target.SHA, zipPath); err != nil {
		return res, err
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return res, fmt.Errorf("فایل دانلودشده سالم نیست: %w", err)
	}
	defer zr.Close()

	// برنامه‌ی تغییرات
	files := map[string]*zip.File{}
	var manifest, write, added, remove []string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		rel, ok := releaseRel(f.Name)
		if !ok || isKept(rel, p) {
			continue
		}
		files[rel] = f
		manifest = append(manifest, rel)
	}
	if len(files) == 0 {
		return res, errors.New("بسته‌ی دانلودشده هیچ فایلی ندارد")
	}
	sort.Strings(manifest)
	for _, rel := range manifest {
		dp := diskPath(p.Path, rel)
		if sameAsZip(dp, files[rel]) {
			res.Unchanged++
			continue
		}
		write = append(write, rel)
		if !exists(dp) {
			added = append(added, rel)
		}
	}
	newSet := map[string]bool{}
	for _, rel := range manifest {
		newSet[fold(rel)] = true
	}
	oldManifest := loadManifest(sd)
	for _, rel := range oldManifest {
		if !newSet[fold(rel)] && !isKept(rel, p) && exists(diskPath(p.Path, rel)) {
			remove = append(remove, rel)
		}
	}

	if err := runCommands(p.Before, p.Path, logf); err != nil {
		return res, err
	}

	if len(write) == 0 && len(remove) == 0 {
		// فایل‌ها از قبل با این نسخه یکی هستند؛ فقط نسخه‌ی نصب‌شده ثبت می‌شود
		_ = saveManifest(sd, manifest)
		st.Current, st.CurrentInfo = target.SHA, &target
		st.LastApply = time.Now()
		_ = saveState(sd, st)
		res.AfterErr = runCommands(p.After, p.Path, logf)
		return res, nil
	}

	// پشتیبان از هر چیزی که بازنویسی یا حذف می‌شود
	var toBackup []string
	addedSet := map[string]bool{}
	for _, a := range added {
		addedSet[a] = true
	}
	for _, rel := range write {
		if !addedSet[rel] {
			toBackup = append(toBackup, rel)
		}
	}
	toBackup = append(toBackup, remove...)
	backup := filepath.Join(sd, "backups", time.Now().Format("20060102-150405.000")+"-"+shortSHA(st.Current)+".zip")
	meta := backupMeta{From: st.Current, FromInfo: st.CurrentInfo, To: target.SHA, At: time.Now(), Added: added, Manifest: oldManifest}
	if err := writeBackup(backup, p.Path, toBackup, meta); err != nil {
		return res, fmt.Errorf("ساخت نسخه‌ی پشتیبان ناموفق بود (چیزی تغییر نکرد): %w", err)
	}

	for _, rel := range write {
		if err := writeZipEntry(files[rel], diskPath(p.Path, rel)); err != nil {
			logf("خطا در نوشتن %s؛ بازگرداندن تغییرات", rel)
			_, rerr := restoreBackup(backup, p.Path)
			os.Remove(backup)
			if rerr != nil {
				return res, fmt.Errorf("نوشتن %s ناموفق بود (%v) و بازگردانی هم کامل نشد: %v", rel, err, rerr)
			}
			return res, fmt.Errorf("نوشتن %s ناموفق بود؛ همه‌چیز به حالت قبل برگشت: %w", rel, err)
		}
		res.Written++
	}
	for _, rel := range remove {
		if err := removeFile(p.Path, rel); err != nil {
			logf("حذف %s ناموفق بود: %v", rel, err)
			continue
		}
		res.Removed++
	}
	if err := saveManifest(sd, manifest); err != nil {
		logf("ذخیره‌ی فهرست فایل‌ها ناموفق بود: %v", err)
	}
	pruneBackups(sd, c.KeepBackups)

	st.Current, st.CurrentInfo = target.SHA, &target
	st.LastApply = time.Now()
	if err := saveState(sd, st); err != nil {
		logf("ذخیره‌ی وضعیت ناموفق بود: %v", err)
	}

	res.AfterErr = runCommands(p.After, p.Path, logf)
	return res, nil
}

// rollback آخرین نسخه‌ی پشتیبان را برمی‌گرداند
func rollback(c *Config, p *Project, st *State, logf func(string, ...any)) (string, error) {
	sd := c.stateDir(p)
	b := listBackups(sd)
	if len(b) == 0 {
		return "", errors.New("نسخه‌ی پشتیبانی برای بازگشت وجود ندارد")
	}
	last := b[len(b)-1]
	logf("بازگردانی از %s", filepath.Base(last))
	meta, err := restoreBackup(last, p.Path)
	if meta == nil {
		return "", err
	}
	_ = saveManifest(sd, meta.Manifest)
	st.Current, st.CurrentInfo = meta.From, meta.FromInfo
	st.LastApply = time.Now()
	_ = saveState(sd, st)
	os.Remove(last)
	if err != nil {
		return "", err
	}
	msg := "به نسخه‌ی قبلی برگشت"
	if meta.From != "" {
		msg = "به نسخه‌ی " + shortSHA(meta.From) + " برگشت"
	}
	if aerr := runCommands(p.After, p.Path, logf); aerr != nil {
		return msg, fmt.Errorf("%s ولی دستور پس از نصب خطا داد: %w", msg, aerr)
	}
	return msg, nil
}

func shortSHA(s string) string {
	if s == "" {
		return "unknown"
	}
	if len(s) > 7 {
		return s[:7]
	}
	return s
}
