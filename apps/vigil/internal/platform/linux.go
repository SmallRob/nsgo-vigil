//go:build linux

package platform

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	ddePowerSchema  = "com.deepin.dde.power"
	ukuiSaverSchema = "org.ukui.screensaver"
	propTap         = "libinput Tapping Enabled"
	propDWT         = "libinput Disable While Typing Enabled"
	fontMarker      = "vigil: sharp-font"
	autoMarker      = "# vigil: autostart-override"
)

var (
	ddePowerKeys  = []string{"line-power-lock-delay", "battery-lock-delay", "line-power-screen-black-delay", "battery-screen-black-delay", "line-power-sleep-delay", "battery-sleep-delay"}
	ukuiSaverKeys = []string{"idle-activation-enabled", "lock-enabled", "user-switch-enabled"}
)

const fontConf = `<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd">
<!-- vigil: sharp-font -->
<fontconfig>
  <match target="font">
    <edit name="antialias" mode="assign"><bool>true</bool></edit>
    <edit name="rgba" mode="assign"><const>rgb</const></edit>
    <edit name="hinting" mode="assign"><bool>true</bool></edit>
    <edit name="hintstyle" mode="assign"><const>hintslight</const></edit>
    <edit name="lcdfilter" mode="assign"><const>lcddefault</const></edit>
  </match>
</fontconfig>
`

type cpuTimes struct{ total, idle uint64 }

type linuxTouchpad struct {
	path  string
	id    int
	name  string
	props map[string]string
}

type linuxSystem struct {
	info    Info
	store   *Store
	cfgDir  string
	selfPID int
	uid     uint32

	mu      sync.Mutex
	prevCPU cpuTimes
	haveCPU bool

	gsMu    sync.Mutex
	gsReady bool
	schemas map[string]bool
	keys    map[string]map[string]bool

	tpMu sync.Mutex
	tp   *linuxTouchpad
}

// New creates the platform system for the current OS.
func New(configDir string) System { return newLinuxSystem(configDir) }

func newLinuxSystem(configDir string) *linuxSystem {
	_ = os.MkdirAll(configDir, 0o755)
	l := &linuxSystem{
		cfgDir:  configDir,
		store:   OpenStore(filepath.Join(configDir, "platform-state.json")),
		selfPID: os.Getpid(),
		uid:     uint32(os.Getuid()),
		schemas: map[string]bool{},
		keys:    map[string]map[string]bool{},
	}
	l.info = l.collectInfo()
	return l
}

func (l *linuxSystem) Info() Info { return l.info }

func (l *linuxSystem) SampleInterval() time.Duration { return time.Second }

func (l *linuxSystem) Close() {}

func (l *linuxSystem) collectInfo() Info {
	host, _ := os.Hostname()
	osName := "Linux"
	id, version := "", ""
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				osName = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
			} else if strings.HasPrefix(line, "ID=") {
				id = strings.Trim(strings.TrimPrefix(line, "ID="), `"`)
			} else if strings.HasPrefix(line, "VERSION_ID=") {
				version = strings.Trim(strings.TrimPrefix(line, "VERSION_ID="), `"`)
			}
		}
	}
	platform := "Linux"
	lowName := strings.ToLower(osName)
	switch {
	case strings.Contains(lowName, "uos") || id == "uos" || strings.Contains(lowName, "deepin"):
		platform = "Linux (统信 UOS)"
	case strings.Contains(lowName, "kylin") || strings.Contains(id, "kylin"):
		platform = "Linux (麒麟 Kylin)"
	}
	kernel := ""
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		kernel = strings.TrimSpace(string(b))
	} else {
		kernel = cmdOut(3*time.Second, "uname", "-r")
	}
	userName := os.Getenv("USER")
	if u, err := user.Current(); err == nil && u.Username != "" {
		userName = u.Username
	}
	cpuModel := ""
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "model name") {
				if i := strings.Index(line, ":"); i >= 0 {
					cpuModel = strings.TrimSpace(line[i+1:])
				}
				break
			}
			if strings.HasPrefix(line, "Hardware") && cpuModel == "" {
				if i := strings.Index(line, ":"); i >= 0 {
					cpuModel = strings.TrimSpace(line[i+1:])
				}
			}
		}
	}
	desk := os.Getenv("XDG_CURRENT_DESKTOP")
	if desk == "" {
		desk = os.Getenv("DESKTOP_SESSION")
	}
	if desk == "" {
		desk = "未知（无 XDG_CURRENT_DESKTOP）"
	}
	sess := os.Getenv("XDG_SESSION_TYPE")
	if sess == "" {
		if os.Getenv("DISPLAY") != "" {
			sess = "x11（按 DISPLAY 推断）"
		} else {
			sess = "tty / 未知"
		}
	}
	return Info{
		OS: "linux", Platform: platform, OSName: osName, Version: version,
		Kernel: kernel, Arch: runtime.GOARCH, Hostname: host, User: userName,
		IsAdmin: os.Getuid() == 0, Desktop: desk, Session: sess,
		CPUModel: cpuModel, Cores: runtime.NumCPU(), MemTotal: l.Mem().Total, ConfigDir: l.cfgDir,
	}
}

// ---- memory & CPU ----

func parseMeminfoKB(text string) map[string]int64 {
	out := map[string]int64{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		i := strings.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		key := line[:i]
		fs := strings.Fields(line[i+1:])
		if len(fs) == 0 {
			continue
		}
		if v, err := strconv.ParseInt(fs[0], 10, 64); err == nil {
			out[key] = v
		}
	}
	return out
}

func (l *linuxSystem) Mem() MemInfo {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return MemInfo{}
	}
	m := parseMeminfoKB(string(b))
	avail := m["MemAvailable"]
	if avail == 0 {
		avail = m["MemFree"] + m["Buffers"] + m["Cached"]
	}
	if avail > m["MemTotal"] {
		avail = m["MemTotal"]
	}
	return MemInfo{
		Total:     m["MemTotal"] * 1024,
		Available: avail * 1024,
		Cached:    (m["Cached"] + m["SReclaimable"]) * 1024,
		SwapTotal: m["SwapTotal"] * 1024,
		SwapFree:  m["SwapFree"] * 1024,
	}
}

func (l *linuxSystem) readCPUTimes() cpuTimes {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}
	}
	line := string(b)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return cpuTimes{}
	}
	var t cpuTimes
	for i := 1; i < len(f); i++ {
		v, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			break
		}
		t.total += v
		if i == 4 || i == 5 {
			t.idle += v
		}
	}
	return t
}

func (l *linuxSystem) CPU() float64 {
	cur := l.readCPUTimes()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.haveCPU {
		l.prevCPU, l.haveCPU = cur, true
		return 0
	}
	prev := l.prevCPU
	l.prevCPU = cur
	if cur.total <= prev.total || cur.idle < prev.idle {
		return 0
	}
	total := float64(cur.total - prev.total)
	idle := float64(cur.idle - prev.idle)
	pct := (total - idle) / total * 100
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}

func (l *linuxSystem) Load1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// ---- volumes ----

func (l *linuxSystem) Volumes() []Volume {
	var out []Volume
	for _, mount := range []string{"/", "/home", "/data"} {
		if mount != "/" {
			if fi, err := os.Stat(mount); err != nil || !fi.IsDir() {
				continue
			}
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(mount, &st); err != nil || st.Blocks == 0 {
			continue
		}
		bsize := int64(st.Bsize)
		out = append(out, Volume{
			Mount: mount, Label: mount, FS: "linux",
			Total: int64(st.Blocks) * bsize,
			Free:  int64(st.Bavail) * bsize,
		})
	}
	return out
}

// ---- processes ----

var linuxProtectedExact = map[string]bool{
	"systemd": true, "init": true, "xorg": true, "xwayland": true, "xinit": true,
	"startdde": true, "dde-dock": true, "dde-desktop": true, "dde-launcher": true,
	"dde-session": true, "dde-session-daemon": true, "dde-daemon": true,
	"kwin": true, "kwin_x11": true, "kwin_wayland": true,
	"dbus-daemon": true, "dbus-launch": true, "dbus-broker": true,
	"pulseaudio": true, "pipewire": true, "wireplumber": true, "gvfsd": true,
	"fcitx": true, "fcitx5": true, "sogou-qimpanel": true, "ibus-daemon": true,
	"vigil": true, "uos": true, "lightdm": true, "sddm": true, "sshd": true,
	"polkitd": true, "dock-daemon": true,
}

var linuxProtectedPrefixes = []string{
	"dde-", "deepin-", "uos-", "ukui-", "kylin-", "startdde", "kwin",
	"xorg", "xwayland", "systemd", "dbus-", "fcitx", "pulseaudio", "pipewire", "wireplumber",
}

func linuxProtected(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return "系统进程"
	}
	if linuxProtectedExact[n] {
		return "系统/桌面关键进程"
	}
	for _, p := range linuxProtectedPrefixes {
		if strings.HasPrefix(n, p) {
			return "系统/桌面关键进程"
		}
	}
	return ""
}

func readLinuxProc(pid int) (ProcInfo, bool) {
	base := fmt.Sprintf("/proc/%d", pid)
	status, err := os.ReadFile(base + "/status")
	if err != nil {
		return ProcInfo{}, false
	}
	p := ProcInfo{PID: pid}
	var uid uint32
	for _, line := range strings.Split(string(status), "\n") {
		i := strings.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		key, val := line[:i], strings.TrimSpace(line[i+1:])
		switch key {
		case "Name":
			p.Name = val
		case "State":
			if fs := strings.Fields(val); len(fs) > 0 {
				p.Reason = fs[0]
			}
		case "PPid":
			p.PPID, _ = strconv.Atoi(val)
		case "Uid":
			if fs := strings.Fields(val); len(fs) > 0 {
				if v, err := strconv.ParseUint(fs[0], 10, 32); err == nil {
					uid = uint32(v)
				}
			}
		case "VmRSS":
			if fs := strings.Fields(val); len(fs) > 0 {
				kb, _ := strconv.ParseInt(fs[0], 10, 64)
				p.Mem = kb * 1024
			}
		}
	}
	if p.Reason == "Z" || p.Reason == "X" {
		return ProcInfo{}, false
	}
	p.Reason = ""
	p.User = strconv.FormatUint(uint64(uid), 10)
	if raw, err := os.ReadFile(base + "/cmdline"); err == nil && len(raw) > 0 {
		parts := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		p.Cmd = strings.Join(parts, " ")
	}
	if p.Name == "" {
		p.Name = filepath.Base(p.Cmd)
	}
	return p, true
}

func (l *linuxSystem) Processes(excludes []string) []ProcInfo {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	all := map[int]ProcInfo{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if p, ok := readLinuxProc(pid); ok {
			all[pid] = p
		}
	}
	anc := map[int]bool{1: true, l.selfPID: true}
	for pid, guard := l.selfPID, 0; pid > 1 && guard < 64; guard++ {
		p, ok := all[pid]
		if !ok {
			break
		}
		anc[p.PID] = true
		if p.PPID == pid {
			break
		}
		pid = p.PPID
	}
	ex := map[string]bool{}
	for _, e := range excludes {
		ex[strings.ToLower(strings.TrimSpace(e))] = true
	}
	var out []ProcInfo
	for _, p := range all {
		if p.User != strconv.FormatUint(uint64(l.uid), 10) || p.PID == 1 {
			continue // only the current user's processes, like the original tool
		}
		low := strings.ToLower(p.Name)
		switch {
		case p.PID == l.selfPID:
			p.Protected, p.Reason = true, "当前程序自身"
		case anc[p.PID]:
			p.Protected, p.Reason = true, "当前程序或父进程"
		case linuxProtected(p.Name) != "":
			p.Protected, p.Reason = true, linuxProtected(p.Name)
		case ex[low]:
			p.Excluded, p.Reason = true, "已在排除名单"
		default:
			p.Killable = true
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Mem != out[j].Mem {
			return out[i].Mem > out[j].Mem
		}
		return out[i].PID < out[j].PID
	})
	return out
}

func (l *linuxSystem) Kill(pid int, force bool) error {
	if pid <= 1 {
		return errors.New("拒绝操作系统关键进程")
	}
	if pid == l.selfPID {
		return errors.New("不能结束 Vigil自身")
	}
	var target *ProcInfo
	for _, p := range l.Processes(nil) {
		if p.PID == pid {
			pp := p
			target = &pp
			break
		}
	}
	if target == nil {
		return errors.New("进程已经不存在或不属于当前用户")
	}
	if target.Protected {
		return fmt.Errorf("拒绝结束：%s（%s）", target.Name, target.Reason)
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(pid, sig); err != nil {
		if errors.Is(err, syscall.EPERM) {
			return errors.New("权限不足，无法结束该进程")
		}
		if errors.Is(err, syscall.ESRCH) {
			return errors.New("进程已经不存在")
		}
		return err
	}
	if force {
		return nil
	}
	time.Sleep(650 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err == nil {
		return ErrStillAlive
	}
	return nil
}

// ---- junk ----

func (l *linuxSystem) trashRoots() []string {
	home := homeDir()
	return []string{filepath.Join(home, ".local", "share", "Trash", "files"), filepath.Join(home, ".local", "share", "Trash", "info")}
}

func (l *linuxSystem) junkDefs() []junkDef {
	home := homeDir()
	return []junkDef{
		{id: "thumbnails", title: "缩略图缓存", desc: "文件管理器/看图软件生成的图片、视频缩略图，删除后按需自动重建", roots: []string{filepath.Join(home, ".cache", "thumbnails")}, cleanable: true},
		{id: "appcache", title: "应用缓存（浏览器 / 开发工具 / 显卡着色器）", desc: "Firefox、Chromium/Chrome/Edge、pip、Go 构建、Mesa 着色器缓存", roots: []string{
			filepath.Join(home, ".cache", "mozilla"), filepath.Join(home, ".cache", "chromium"),
			filepath.Join(home, ".cache", "google-chrome"), filepath.Join(home, ".cache", "msedge"),
			filepath.Join(home, ".cache", "pip"), filepath.Join(home, ".cache", "go-build"),
			filepath.Join(home, ".cache", "mesa_shader_cache"),
		}, cleanable: true},
		{id: "trash", title: "回收站", desc: "已删除到回收站的文件，清空后不可恢复", roots: l.trashRoots(), cleanable: true},
		{id: "usertmp", title: "用户临时文件（/tmp、/var/tmp 中超过 24 小时）", desc: "只清理属于当前用户、超过 24 小时未修改的临时文件和目录", cleanable: true},
		{id: "aptcache", title: "系统软件包缓存（/var/cache/apt/archives）", desc: "系统升级/安装软件留下的 .deb 安装包", roots: []string{"/var/cache/apt/archives"}, cleanable: false, note: "需要管理员权限，仅统计大小（本工具不调用 sudo）"},
	}
}

func (l *linuxSystem) scanUserTmp() (int64, int) {
	cutoff := time.Now().Add(-24 * time.Hour)
	var bytes int64
	var files int
	for _, dir := range []string{"/tmp", "/var/tmp"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || info.ModTime().After(cutoff) || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || st.Uid != l.uid {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if info.IsDir() {
				b, n := walkSize(p)
				bytes += b
				files += n
			} else if info.Mode().IsRegular() {
				bytes += info.Size()
				files++
			}
		}
	}
	return bytes, files
}

func (l *linuxSystem) cleanUserTmp() (int64, int, []string) {
	cutoff := time.Now().Add(-24 * time.Hour)
	var freed int64
	var removed int
	var errs []string
	for _, dir := range []string{"/tmp", "/var/tmp"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if name == fmt.Sprintf("vigil-%d", l.selfPID) || name == ".X11-unix" || name == ".ICE-unix" {
				continue
			}
			info, ierr := e.Info()
			if ierr != nil || info.ModTime().After(cutoff) || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || st.Uid != l.uid || (!info.IsDir() && !info.Mode().IsRegular()) {
				continue
			}
			p := filepath.Join(dir, name)
			b, n := info.Size(), 1
			if info.IsDir() {
				b, n = walkSize(p)
			}
			if rerr := os.RemoveAll(p); rerr != nil {
				addErr(&errs, rerr)
				continue
			}
			freed += b
			removed += n
		}
	}
	return freed, removed, errs
}

func (l *linuxSystem) ScanJunk(progress Progress) []JunkCategory {
	defs := l.junkDefs()
	out := make([]JunkCategory, 0, len(defs))
	for i, d := range defs {
		if progress != nil {
			progress(i, len(defs), d.title)
		}
		cat := JunkCategory{ID: d.id, Title: d.title, Desc: d.desc, Roots: d.roots, Cleanable: d.cleanable, NeedsAdmin: d.needsAdmin, Note: d.note}
		if d.id == "usertmp" {
			cat.Bytes, cat.Files = l.scanUserTmp()
		} else {
			cat.Bytes, cat.Files = ScanRoots(FilterExisting(d.roots))
		}
		out = append(out, cat)
	}
	if progress != nil {
		progress(len(defs), len(defs), "")
	}
	return out
}

func (l *linuxSystem) CleanJunk(ids []string, progress Progress) CleanResult {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var defs []junkDef
	for _, d := range l.junkDefs() {
		if want[d.id] && d.cleanable {
			defs = append(defs, d)
		}
	}
	var res CleanResult
	for i, d := range defs {
		if progress != nil {
			progress(i, len(defs), d.title)
		}
		if d.id == "usertmp" {
			freed, removed, errs := l.cleanUserTmp()
			res.Freed += freed
			res.Removed += removed
			res.Errors = append(res.Errors, errs...)
			continue
		}
		st := CleanRoots(FilterExisting(d.roots), CleanOpts{})
		res.Freed += st.Freed
		res.Removed += st.Removed
		res.Errors = append(res.Errors, st.Errors...)
	}
	if progress != nil {
		progress(len(defs), len(defs), "")
	}
	return res
}

// ---- memory trim ----

func (l *linuxSystem) dropUserCachePages() int {
	const maxFiles = 6000
	deadline := time.Now().Add(4 * time.Second)
	dropped := 0
	home := homeDir()
	roots := []string{filepath.Join(home, ".cache"), filepath.Join(home, ".local", "share", "Trash", "files")}
	for _, root := range roots {
		if dropped >= maxFiles || time.Now().After(deadline) {
			break
		}
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			if dropped >= maxFiles || time.Now().After(deadline) {
				return filepath.SkipAll
			}
			f, oerr := os.Open(path)
			if oerr != nil {
				return nil
			}
			if unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED) == nil {
				dropped++
			}
			_ = f.Close()
			return nil
		})
	}
	return dropped
}

func (l *linuxSystem) CleanMemory() (MemCleanResult, error) {
	before := l.Mem()
	unix.Sync()
	dropped := l.dropUserCachePages()
	runtime.GC()
	debug.FreeOSMemory()
	time.Sleep(150 * time.Millisecond)
	after := l.Mem()
	res := MemCleanResult{BeforeAvail: before.Available, AfterAvail: after.Available, Processes: dropped}
	if after.Available > before.Available {
		res.Released = after.Available - before.Available
	}
	res.Detail = fmt.Sprintf("已同步磁盘并释放 %d 个用户缓存文件的干净页", dropped)
	if l.uid != 0 {
		res.Detail += "（普通用户不能写 drop_caches，变化不明显属正常）"
	}
	return res, nil
}

// ---- gsettings helpers ----

func (l *linuxSystem) gsInit() {
	l.gsMu.Lock()
	defer l.gsMu.Unlock()
	if l.gsReady {
		return
	}
	l.gsReady = true
	if _, err := exec.LookPath("gsettings"); err != nil {
		return
	}
	out, err := runCmd(4*time.Second, "gsettings", "list-schemas")
	if err != nil {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			l.schemas[s] = true
		}
	}
}

func (l *linuxSystem) gsHasSchema(schema string) bool {
	l.gsInit()
	l.gsMu.Lock()
	defer l.gsMu.Unlock()
	return l.schemas[schema]
}

func (l *linuxSystem) gsHasKey(schema, key string) bool {
	if !l.gsHasSchema(schema) {
		return false
	}
	l.gsMu.Lock()
	ks, ok := l.keys[schema]
	if !ok {
		ks = map[string]bool{}
		if out, err := runCmd(3*time.Second, "gsettings", "list-keys", schema); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if s := strings.TrimSpace(line); s != "" {
					ks[s] = true
				}
			}
		}
		l.keys[schema] = ks
	}
	defer l.gsMu.Unlock()
	return ks[key]
}

func (l *linuxSystem) gsGet(schema, key string) (string, error) {
	out, err := runCmd(2*time.Second, "gsettings", "get", schema, key)
	if err != nil {
		return "", errors.New(firstLine(out))
	}
	return strings.TrimSpace(out), nil
}

func (l *linuxSystem) gsSet(schema, key, raw string) error {
	out, err := runCmd(2*time.Second, "gsettings", "set", schema, key, raw)
	if err != nil {
		return errors.New(firstLine(out))
	}
	return nil
}

func (l *linuxSystem) gsReset(schema, key string) error {
	out, err := runCmd(2*time.Second, "gsettings", "reset", schema, key)
	if err != nil {
		return errors.New(firstLine(out))
	}
	return nil
}

// ---- touchpad ----

var xinputIDRe = regexp.MustCompile(`id=(\d+)`)

func (l *linuxSystem) touchpad() *linuxTouchpad {
	l.tpMu.Lock()
	defer l.tpMu.Unlock()
	if l.tp != nil {
		return l.tp
	}
	t := &linuxTouchpad{props: map[string]string{}}
	l.tp = t
	path, err := exec.LookPath("xinput")
	if err != nil {
		return t
	}
	out, err := runCmd(2*time.Second, "xinput", "list")
	if err != nil {
		return t
	}
	for _, line := range strings.Split(out, "\n") {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "slave") || !strings.Contains(lower, "pointer") {
			continue
		}
		isPad := strings.Contains(lower, "touchpad") || strings.Contains(lower, "touch pad") ||
			strings.Contains(lower, "trackpad") || strings.Contains(line, "触摸板") || strings.Contains(line, "触控板")
		if !isPad {
			continue
		}
		m := xinputIDRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		name := line
		if i := strings.Index(name, "↳"); i >= 0 {
			name = name[i+len("↳"):]
		}
		if i := strings.Index(name, "id="); i >= 0 {
			name = name[:i]
		}
		t.path, t.id, t.name = path, id, strings.TrimSpace(name)
		t.props = l.readTouchpadProps(t)
		break
	}
	if len(t.props) == 0 {
		t.id, t.name, t.props = 0, "", nil
	}
	return t
}

func (l *linuxSystem) readTouchpadProps(t *linuxTouchpad) map[string]string {
	props := map[string]string{}
	if t.path == "" || t.id == 0 {
		return props
	}
	out, err := runCmd(2*time.Second, "xinput", "list-props", strconv.Itoa(t.id))
	if err != nil {
		return props
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		i := strings.LastIndex(line, ":")
		if i < 0 {
			continue
		}
		left, val := strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
		if j := strings.LastIndex(left, " ("); j > 0 && strings.HasSuffix(left, ")") {
			left = left[:j]
		}
		if left != "" {
			props[left] = val
		}
	}
	return props
}

func (l *linuxSystem) touchpadAvailable() bool {
	t := l.touchpad()
	if t.path == "" || t.id == 0 {
		return false
	}
	_, ok := t.props[propTap]
	return ok
}

func (l *linuxSystem) touchpadReason() string {
	t := l.touchpad()
	switch {
	case t.path == "":
		return "未安装 xinput 命令，无法调整触摸板"
	case t.id == 0:
		return "未检测到触摸板"
	default:
		return "触摸板不是 libinput 驱动，无法调整"
	}
}

func (l *linuxSystem) touchpadProp(prop string) (on bool, ok bool) {
	t := l.touchpad()
	v, exists := t.props[prop]
	return v == "1", exists
}

func (l *linuxSystem) touchpadSet(prop string, on bool) error {
	t := l.touchpad()
	if !l.touchpadAvailable() {
		return errors.New(l.touchpadReason())
	}
	if _, ok := t.props[prop]; !ok {
		return errors.New("当前触摸板不支持该项")
	}
	v := "0"
	if on {
		v = "1"
	}
	out, err := runCmd(3*time.Second, t.path, "set-prop", strconv.Itoa(t.id), prop, v)
	if err != nil {
		msg := firstLine(out)
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	t.props = l.readTouchpadProps(t)
	return nil
}

// ---- font ----

func (l *linuxSystem) fontPath() string {
	return filepath.Join(homeDir(), ".config", "fontconfig", "fonts.conf")
}
func (l *linuxSystem) fontBackupPath() string { return filepath.Join(l.cfgDir, "fonts.conf.bak") }

func (l *linuxSystem) fontOn() bool {
	data, err := os.ReadFile(l.fontPath())
	return err == nil && strings.Contains(string(data), fontMarker)
}

func (l *linuxSystem) fontSet(on bool) error {
	if on {
		dir := filepath.Dir(l.fontPath())
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if data, err := os.ReadFile(l.fontPath()); err == nil && !strings.Contains(string(data), fontMarker) {
			_ = os.MkdirAll(l.cfgDir, 0o755)
			if werr := os.WriteFile(l.fontBackupPath(), data, 0o644); werr != nil {
				return werr
			}
		}
		if err := os.WriteFile(l.fontPath(), []byte(fontConf), 0o644); err != nil {
			return err
		}
		go func() {
			if _, err := exec.LookPath("fc-cache"); err == nil {
				_, _ = runCmd(15*time.Second, "fc-cache")
			}
		}()
		return nil
	}
	if err := os.Remove(l.fontPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if data, err := os.ReadFile(l.fontBackupPath()); err == nil {
		if werr := os.WriteFile(l.fontPath(), data, 0o644); werr != nil {
			return werr
		}
		_ = os.Remove(l.fontBackupPath())
	}
	go func() {
		if _, err := exec.LookPath("fc-cache"); err == nil {
			_, _ = runCmd(15*time.Second, "fc-cache")
		}
	}()
	return nil
}

// ---- power ----

func (l *linuxSystem) powerKeys() (ddeKeys, ukuiKeys []string, hasXset bool) {
	for _, k := range ddePowerKeys {
		if l.gsHasKey(ddePowerSchema, k) {
			ddeKeys = append(ddeKeys, k)
		}
	}
	for _, k := range ukuiSaverKeys {
		if l.gsHasKey(ukuiSaverSchema, k) {
			ukuiKeys = append(ukuiKeys, k)
		}
	}
	if _, err := exec.LookPath("xset"); err == nil && os.Getenv("DISPLAY") != "" {
		hasXset = true
	}
	return
}

func (l *linuxSystem) xsetOn() (on bool, ok bool) {
	out, err := runCmd(2*time.Second, "xset", "q")
	if err != nil || out == "" {
		return false, false
	}
	timeoutZero := false
	for _, line := range strings.Split(out, "\n") {
		fl := strings.TrimSpace(line)
		if strings.HasPrefix(fl, "timeout:") {
			f := strings.Fields(fl)
			if len(f) >= 2 && f[1] == "0" {
				timeoutZero = true
			}
		}
	}
	dpmsOff := strings.Contains(out, "DPMS is Disabled") || strings.Contains(out, "does not have the DPMS Extension")
	return timeoutZero && dpmsOff, true
}

func (l *linuxSystem) powerOn() bool {
	ddeKeys, ukuiKeys, hasXset := l.powerKeys()
	if len(ddeKeys) == 0 && len(ukuiKeys) == 0 && !hasXset {
		return false
	}
	any := false
	for _, k := range ddeKeys {
		any = true
		v, err := l.gsGet(ddePowerSchema, k)
		if err != nil || strings.TrimSpace(v) != "0" {
			return false
		}
	}
	for _, k := range ukuiKeys {
		any = true
		v, err := l.gsGet(ukuiSaverSchema, k)
		if err != nil || strings.TrimSpace(v) != "false" {
			return false
		}
	}
	if hasXset {
		any = true
		if on, ok := l.xsetOn(); !ok || !on {
			return false
		}
	}
	return any
}

func (l *linuxSystem) powerBackends(ddeKeys, ukuiKeys []string, hasXset bool) string {
	var parts []string
	if len(ddeKeys) > 0 {
		parts = append(parts, "统信电源策略")
	}
	if len(ukuiKeys) > 0 {
		parts = append(parts, "UKUI 屏保")
	}
	if hasXset {
		parts = append(parts, "X11 屏保")
	}
	return strings.Join(parts, " + ")
}

func (l *linuxSystem) powerSet(on bool) error {
	ddeKeys, ukuiKeys, hasXset := l.powerKeys()
	saved := map[string]string{}
	_ = l.store.Get("linux.power.saved", &saved)
	if saved == nil {
		saved = map[string]string{}
	}
	var errs []string
	note := func(k string, err error) {
		if err != nil {
			errs = append(errs, k+"："+err.Error())
		}
	}
	for _, k := range ddeKeys {
		key := ddePowerSchema + "/" + k
		if on {
			if _, ok := saved[key]; !ok {
				if v, err := l.gsGet(ddePowerSchema, k); err == nil {
					saved[key] = v
				}
			}
			note(k, l.gsSet(ddePowerSchema, k, "0"))
			continue
		}
		if v, ok := saved[key]; ok && v != "" {
			note(k, l.gsSet(ddePowerSchema, k, v))
		} else {
			note(k, l.gsReset(ddePowerSchema, k))
		}
		delete(saved, key)
	}
	for _, k := range ukuiKeys {
		key := ukuiSaverSchema + "/" + k
		if on {
			if _, ok := saved[key]; !ok {
				if v, err := l.gsGet(ukuiSaverSchema, k); err == nil {
					saved[key] = v
				}
			}
			note(k, l.gsSet(ukuiSaverSchema, k, "false"))
			continue
		}
		if v, ok := saved[key]; ok && v != "" {
			note(k, l.gsSet(ukuiSaverSchema, k, v))
		} else {
			note(k, l.gsReset(ukuiSaverSchema, k))
		}
		delete(saved, key)
	}
	if hasXset {
		if on {
			_, _ = runCmd(2*time.Second, "xset", "s", "off")
			_, _ = runCmd(2*time.Second, "xset", "s", "0", "0")
			_, _ = runCmd(2*time.Second, "xset", "-dpms")
		} else {
			_, _ = runCmd(2*time.Second, "xset", "s", "default")
			_, _ = runCmd(2*time.Second, "xset", "s", "on")
			_, _ = runCmd(2*time.Second, "xset", "+dpms")
		}
	}
	l.store.Set("linux.power.saved", saved)
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "；"))
	}
	return nil
}

// ---- tweaks ----

func (l *linuxSystem) Tweaks() []Tweak {
	ddeKeys, ukuiKeys, hasXset := l.powerKeys()
	powerAvail := len(ddeKeys) > 0 || len(ukuiKeys) > 0 || hasXset
	padAvail := l.touchpadAvailable()
	tweaks := []Tweak{
		{
			ID: "power", Title: "关闭自动锁屏、息屏和待机",
			Desc: "演示、投屏时保持屏幕常亮；接管 DDE / UKUI 电源策略与 X11 屏保", Category: "性能与电源",
			Scope: "持久生效", Available: powerAvail,
			Unavail: "未找到 DDE / UKUI 电源配置，也没有可用的 X11 显示",
			Read: func() (bool, string) {
				if !powerAvail {
					return false, "不可用：未找到 DDE / UKUI 电源配置，也没有可用的 X11 显示"
				}
				if l.powerOn() {
					return true, "已生效：" + l.powerBackends(ddeKeys, ukuiKeys, hasXset)
				}
				return false, "将接管：" + l.powerBackends(ddeKeys, ukuiKeys, hasXset)
			},
			Set: l.powerSet,
		},
		{
			ID: "font", Title: "字体清晰（次像素渲染）",
			Desc: "提升 1080p 屏幕文字锐度，只写用户级 fontconfig，重开应用后生效", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				if l.fontOn() {
					d := "已写入 ~/.config/fontconfig/fonts.conf"
					if _, err := os.Stat(l.fontBackupPath()); err == nil {
						d += "，原有配置已备份"
					}
					return true, d
				}
				return false, "按系统默认渲染；开启只写用户级 fontconfig，不动系统文件"
			},
			Set: l.fontSet,
		},
		{
			ID: "tap", Title: "触摸板轻触点击",
			Desc: "轻点即单击，不用用力按下（libinput，仅当前 X11 会话）", Category: "显示与交互",
			Scope: "仅当前会话", Available: padAvail, Unavail: l.touchpadReason(),
			Read: func() (bool, string) {
				if !padAvail {
					return false, "不可用：" + l.touchpadReason()
				}
				on, _ := l.touchpadProp(propTap)
				t := l.touchpad()
				if on {
					return true, "已开启（" + t.name + "）：轻点 = 左键单击"
				}
				return false, "将调整：" + t.name + "（仅当前 X11 会话）"
			},
			Set: func(on bool) error { return l.touchpadSet(propTap, on) },
		},
		{
			ID: "dwt", Title: "打字时防触摸板误触",
			Desc: "键盘输入时自动忽略触摸板，避免手掌误触导致光标乱跳", Category: "显示与交互",
			Scope: "仅当前会话", Available: padAvail, Unavail: l.touchpadReason(),
			Read: func() (bool, string) {
				if !padAvail {
					return false, "不可用：" + l.touchpadReason()
				}
				on, ok := l.touchpadProp(propDWT)
				t := l.touchpad()
				if !ok {
					return false, "不可用：这块触摸板没有 Disable While Typing 属性"
				}
				if on {
					return true, "已开启（" + t.name + "）：打字时触摸板暂时失效"
				}
				return false, "将调整：" + t.name + "（仅当前 X11 会话）"
			},
			Set: func(on bool) error { return l.touchpadSet(propDWT, on) },
		},
	}
	// Drop tweaks the touchpad doesn't support at all.
	if padAvail {
		if _, ok := l.touchpadProp(propDWT); !ok {
			tweaks[3].Available = false
			tweaks[3].Unavail = "这块触摸板没有 Disable While Typing 属性"
		}
	}
	return tweaks
}

// ---- autostart (XDG desktop files) ----

func parseDesktop(data string) map[string]string {
	fields := map[string]string{}
	section := ""
	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line[1 : len(line)-1]
			continue
		}
		if section != "Desktop Entry" {
			continue
		}
		if i := strings.Index(line, "="); i > 0 {
			fields[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+1:])
		}
	}
	return fields
}

func pickField(fields map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := fields[k]; v != "" {
			return v
		}
	}
	return ""
}

func userConfigHome() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".config")
}

func withMarker(data string) string {
	if strings.Contains(data, autoMarker) {
		return data
	}
	data = strings.ReplaceAll(data, "\r\n", "\n")
	return autoMarker + "\n" + data
}

func mergeHidden(data string, hidden bool) string {
	val := "false"
	if hidden {
		val = "true"
	}
	data = strings.ReplaceAll(data, "\r\n", "\n")
	lines := strings.Split(data, "\n")
	var out []string
	section := ""
	inserted, seenSection := false, false
	insert := func() {
		if !inserted {
			out = append(out, "Hidden="+val)
			inserted = true
		}
	}
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			if section == "Desktop Entry" {
				insert()
			}
			section = t[1 : len(t)-1]
			if section == "Desktop Entry" {
				seenSection = true
			}
			out = append(out, line)
			continue
		}
		if section == "Desktop Entry" && strings.HasPrefix(t, "Hidden=") {
			insert()
			continue
		}
		out = append(out, line)
	}
	if section == "Desktop Entry" {
		insert()
	}
	if !seenSection {
		out = append([]string{"[Desktop Entry]", "Hidden=" + val}, out...)
	}
	return strings.Join(out, "\n")
}

func writeFileMkdir(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func (l *linuxSystem) Autostart() []AutoItem {
	sysDirs := []string{"/etc/xdg/autostart"}
	if extra := os.Getenv("XDG_CONFIG_DIRS"); extra != "" {
		for _, d := range strings.Split(extra, ":") {
			if d != "" && d != "/etc/xdg" {
				sysDirs = append(sysDirs, filepath.Join(d, "autostart"))
			}
		}
	}
	userDir := filepath.Join(userConfigHome(), "autostart")
	type pair struct{ sys, user string }
	files := map[string]*pair{}
	add := func(dir string, sys bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".desktop") {
				continue
			}
			base := e.Name()
			pr := files[base]
			if pr == nil {
				pr = &pair{}
				files[base] = pr
			}
			if sys {
				if pr.sys == "" {
					pr.sys = filepath.Join(dir, base)
				}
			} else {
				pr.user = filepath.Join(dir, base)
			}
		}
	}
	for _, d := range sysDirs {
		add(d, true)
	}
	add(userDir, false)
	var items []AutoItem
	for base, pr := range files {
		var sysF, userF map[string]string
		if b, err := os.ReadFile(pr.sys); err == nil {
			sysF = parseDesktop(string(b))
		}
		if b, err := os.ReadFile(pr.user); err == nil {
			userF = parseDesktop(string(b))
		}
		eff := map[string]string{}
		for k, v := range sysF {
			eff[k] = v
		}
		for k, v := range userF {
			eff[k] = v
		}
		if eff["NoDisplay"] == "true" {
			continue
		}
		hasUser := userF != nil
		hidden := eff["Hidden"] == "true"
		if hidden && !hasUser {
			continue
		}
		name := pickField(eff, "Name[zh_CN]", "Name[zh-CN]", "Name")
		if name == "" {
			name = strings.TrimSuffix(base, ".desktop")
		}
		items = append(items, AutoItem{
			ID: "xdg:" + base, Name: name, Cmd: pickField(eff, "Exec"),
			Source:   "XDG 自启动（/etc/xdg/autostart + ~/.config/autostart）",
			Location: pr.sys, Enabled: !hidden, Kind: "xdg", Key: base,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	return items
}

func (l *linuxSystem) SetAutostart(item AutoItem, enabled bool) error {
	if item.Kind != "xdg" {
		return errors.New("不支持的启动项类型")
	}
	userDir := filepath.Join(userConfigHome(), "autostart")
	userPath := filepath.Join(userDir, item.Key)
	userData, userErr := os.ReadFile(userPath)
	var sysData []byte
	var sysErr error
	if item.Location != "" {
		sysData, sysErr = os.ReadFile(item.Location)
	} else {
		sysErr = os.ErrNotExist
	}
	if enabled {
		if userErr == nil && strings.Contains(string(userData), autoMarker) &&
			!(sysErr == nil && parseDesktop(string(sysData))["Hidden"] == "true") {
			if err := os.Remove(userPath); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		if userErr == nil {
			return writeFileMkdir(userPath, mergeHidden(withMarker(string(userData)), false))
		}
		if sysErr == nil {
			return writeFileMkdir(userPath, mergeHidden(withMarker(string(sysData)), false))
		}
		return nil
	}
	if userErr == nil {
		return writeFileMkdir(userPath, mergeHidden(withMarker(string(userData)), true))
	}
	if sysErr == nil {
		return writeFileMkdir(userPath, mergeHidden(withMarker(string(sysData)), true))
	}
	return nil
}

// ---- diagnostics ----

func (l *linuxSystem) Diagnostics() []DiagItem {
	ddeKeys, ukuiKeys, hasXset := l.powerKeys()
	var powerParts []string
	if len(ddeKeys) > 0 {
		powerParts = append(powerParts, "统信 DDE 电源策略")
	}
	if len(ukuiKeys) > 0 {
		powerParts = append(powerParts, "UKUI 屏保与锁屏")
	}
	if hasXset {
		powerParts = append(powerParts, "X11 屏保 xset（仅当前会话）")
	}
	powerDetail := "无（需要 X11 会话且安装 DDE / UKUI 配置服务）"
	if len(powerParts) > 0 {
		powerDetail = strings.Join(powerParts, "、")
	}
	padDetail := l.touchpadReason()
	if l.touchpadAvailable() {
		padDetail = "xinput + libinput（" + l.touchpad().name + "）"
	}
	gsDetail := "不可用（不影响其它开关）"
	if l.gsHasSchema(ddePowerSchema) || l.gsHasSchema(ukuiSaverSchema) {
		gsDetail = "可用"
	}
	return []DiagItem{
		{Name: "锁屏 / 息屏 / 待机", OK: len(powerParts) > 0, Detail: powerDetail},
		{Name: "gsettings", OK: gsDetail == "可用", Detail: gsDetail},
		{Name: "字体次像素渲染", OK: true, Detail: "用户级 fontconfig（~/.config/fontconfig/fonts.conf）"},
		{Name: "触摸板", OK: l.touchpadAvailable(), Detail: padDetail},
		{Name: "开机自启", OK: true, Detail: "/etc/xdg/autostart + ~/.config/autostart（XDG 覆盖）"},
		{Name: "内存 / CPU 采样", OK: true, Detail: "/proc/meminfo + /proc/stat + /proc/loadavg"},
		{Name: "进程管理", OK: true, Detail: "仅当前用户进程；关键桌面进程受保护"},
		{Name: "系统托盘", OK: true, Detail: "NSGo 原生系统托盘（关闭窗口收进托盘常驻）"},
	}
}

func (l *linuxSystem) Advice() string {
	switch {
	case !l.powerKeysAvailable():
		return "未识别到统信 DDE / 麒麟 UKUI 的配置服务，也没有可用的 X11 显示，锁屏优化不可用。请在图形桌面的终端里启动本程序。触摸板两项走 X11 设备属性，只对当前会话有效，重新登录后需重新开启；其余功能基于 /proc 与用户目录，始终可用。"
	case l.gsHasSchema(ddePowerSchema) || l.gsHasSchema(ukuiSaverSchema):
		return "已识别到桌面自带的配置服务：锁屏、息屏与字体渲染的改动写进用户级配置，注销重登后仍然有效。触摸板两项走 X11 设备属性，仅当前会话有效；重启后本程序会自动恢复上次开启的项。本程序全程以当前用户身份运行，不调用 sudo，所有改动都落在用户目录或用户自己的会话里。"
	default:
		return "只识别到 X11 通用后端（xset）：锁屏/息屏优化在当前会话内有效，重新登录后需重新开启。其余功能（字体、垃圾清理、内存整理、进程管理、自启）不依赖桌面配置服务。"
	}
}

func (l *linuxSystem) powerKeysAvailable() bool {
	ddeKeys, ukuiKeys, hasXset := l.powerKeys()
	return len(ddeKeys) > 0 || len(ukuiKeys) > 0 || hasXset
}
