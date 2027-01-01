//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type darwinSystem struct {
	info    Info
	store   *Store
	cfgDir  string
	selfPID int

	cpuMu sync.Mutex
	cpu   float64
	load1 float64
	stop  chan struct{}

	caffMu  sync.Mutex
	caffCmd *exec.Cmd
	caffOn  bool
}

// New creates the platform system for the current OS.
func New(configDir string) System { return newDarwinSystem(configDir) }

func newDarwinSystem(configDir string) *darwinSystem {
	_ = os.MkdirAll(configDir, 0o755)
	d := &darwinSystem{
		cfgDir:  configDir,
		store:   OpenStore(filepath.Join(configDir, "platform-state.json")),
		selfPID: os.Getpid(),
		stop:    make(chan struct{}),
	}
	d.info = d.collectInfo()
	go d.cpuLoop()
	var want bool
	if d.store.Get("session.keepawake", &want) && want {
		_ = d.keepAwakeSet(true)
	}
	return d
}

func (d *darwinSystem) Info() Info { return d.info }

func (d *darwinSystem) SampleInterval() time.Duration { return time.Second }

func (d *darwinSystem) Close() {
	select {
	case <-d.stop:
	default:
		close(d.stop)
	}
	d.caffMu.Lock()
	if d.caffCmd != nil && d.caffCmd.Process != nil {
		_ = d.caffCmd.Process.Kill()
	}
	d.caffCmd = nil
	d.caffOn = false
	d.caffMu.Unlock()
}

func (d *darwinSystem) collectInfo() Info {
	host, _ := os.Hostname()
	user := os.Getenv("USER")
	if user == "" {
		if u, err := os.UserHomeDir(); err == nil {
			user = filepath.Base(u)
		}
	}
	uid := os.Getuid()
	isAdmin := uid == 0
	if !isAdmin {
		if groups := cmdOut(3*time.Second, "id", "-Gn"); groups != "" {
			for _, g := range strings.Fields(groups) {
				if g == "admin" || g == "wheel" {
					isAdmin = true
					break
				}
			}
		}
	}
	prod := cmdOut(3*time.Second, "sw_vers", "-productName")
	if prod == "" {
		prod = "macOS"
	}
	ver := cmdOut(3*time.Second, "sw_vers", "-productVersion")
	build := cmdOut(3*time.Second, "sw_vers", "-buildVersion")
	kernel := cmdOut(3*time.Second, "uname", "-r")
	osName := strings.TrimSpace(prod + " " + ver)
	if build != "" {
		osName += " (" + build + ")"
	}
	model := cmdOut(3*time.Second, "sysctl", "-n", "hw.model")
	cpuModel := cmdOut(3*time.Second, "sysctl", "-n", "machdep.cpu.brand_string")
	if cpuModel == "" {
		cpuModel = model
	}
	cores, _ := strconv.Atoi(strings.TrimSpace(cmdOut(3*time.Second, "sysctl", "-n", "hw.ncpu")))
	if cores <= 0 {
		cores = runtime.NumCPU()
	}
	memTotal, _ := strconv.ParseInt(strings.TrimSpace(cmdOut(3*time.Second, "sysctl", "-n", "hw.memsize")), 10, 64)
	if memTotal == 0 {
		memTotal = d.Mem().Total
	}
	return Info{
		OS:        "darwin",
		Platform:  "macOS",
		OSName:    osName,
		Version:   ver,
		Kernel:    "Darwin " + strings.TrimSpace(kernel),
		Arch:      runtime.GOARCH,
		Hostname:  host,
		User:      user,
		IsAdmin:   isAdmin,
		Desktop:   "Aqua 图形会话",
		Session:   "Aqua",
		CPUModel:  strings.TrimSpace(cpuModel),
		Cores:     cores,
		MemTotal:  memTotal,
		ConfigDir: d.cfgDir,
	}
}

// ---- memory & CPU ----

func parseMemNumber(s string) int64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "B"))
	if s == "" {
		return 0
	}
	mult := float64(1)
	switch s[len(s)-1] {
	case 'K', 'k':
		mult = 1 << 10
		s = s[:len(s)-1]
	case 'M', 'm':
		mult = 1 << 20
		s = s[:len(s)-1]
	case 'G', 'g':
		mult = 1 << 30
		s = s[:len(s)-1]
	case 'T', 't':
		mult = 1 << 40
		s = s[:len(s)-1]
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return int64(v * mult)
}

func (d *darwinSystem) Mem() MemInfo {
	var mi MemInfo
	mi.Total, _ = strconv.ParseInt(strings.TrimSpace(cmdOut(3*time.Second, "sysctl", "-n", "hw.memsize")), 10, 64)
	out := cmdOut(3*time.Second, "vm_stat")
	pageSize := int64(4096)
	vals := map[string]int64{}
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "page size of "); i >= 0 {
			rest := strings.TrimSpace(line[i+len("page size of "):])
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				if v, err := strconv.ParseInt(fields[0], 10, 64); err == nil && v > 0 {
					pageSize = v
				}
			}
			continue
		}
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		key := strings.TrimSpace(line[:i])
		num := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line[i+1:]), "."))
		if v, err := strconv.ParseInt(num, 10, 64); err == nil {
			vals[key] = v
		}
	}
	free := vals["Pages free"] + vals["Pages inactive"] + vals["Pages speculative"]
	mi.Available = free * pageSize
	mi.Cached = vals["File-backed pages"] * pageSize
	if mi.Available > mi.Total {
		mi.Available = mi.Total
	}
	// Swap usage: "total = 2048.00M  used = 1024.00M  free = 1024.00M  (encrypted)"
	swap := cmdOut(3*time.Second, "sysctl", "-n", "vm.swapusage")
	parts := strings.Split(swap, "=")
	for i := 0; i+1 < len(parts); i++ {
		key := strings.TrimSpace(parts[i])
		fields := strings.Fields(strings.TrimSpace(parts[i+1]))
		if len(fields) == 0 {
			continue
		}
		val := parseMemNumber(fields[0])
		switch {
		case strings.HasSuffix(key, "total"):
			mi.SwapTotal = val
		case strings.HasSuffix(key, "free"):
			mi.SwapFree = val
		}
	}
	return mi
}

func (d *darwinSystem) cpuLoop() {
	d.sampleCPU()
	t := time.NewTicker(6 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-t.C:
			d.sampleCPU()
		}
	}
}

func (d *darwinSystem) sampleCPU() {
	out, err := runCmd(8*time.Second, "top", "-l", "2", "-s", "1", "-n", "0")
	if err == nil || out != "" {
		if idx := strings.LastIndex(out, "CPU usage:"); idx >= 0 {
			line := out[idx:]
			if nl := strings.IndexByte(line, '\n'); nl >= 0 {
				line = line[:nl]
			}
			for _, part := range strings.Split(line, ",") {
				if !strings.Contains(part, "idle") {
					continue
				}
				if i := strings.Index(part, "%"); i > 0 {
					num := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(part[:i]), "CPU usage:"))
					// First piece may be "CPU usage: 3.12%"
					if j := strings.LastIndex(num, ":"); j >= 0 {
						num = strings.TrimSpace(num[j+1:])
					}
					if v, perr := strconv.ParseFloat(num, 64); perr == nil {
						cpu := 100 - v
						if cpu < 0 {
							cpu = 0
						}
						if cpu > 100 {
							cpu = 100
						}
						d.cpuMu.Lock()
						d.cpu = cpu
						d.cpuMu.Unlock()
					}
				}
			}
		}
	}
	if load := cmdOut(3*time.Second, "sysctl", "-n", "vm.loadavg"); load != "" {
		// "{ 1.23 2.34 3.45 }"
		fields := strings.Fields(strings.Trim(load, "{} "))
		if len(fields) > 0 {
			if v, perr := strconv.ParseFloat(fields[0], 64); perr == nil {
				d.cpuMu.Lock()
				d.load1 = v
				d.cpuMu.Unlock()
			}
		}
	}
}

func (d *darwinSystem) CPU() float64 {
	d.cpuMu.Lock()
	defer d.cpuMu.Unlock()
	return d.cpu
}

func (d *darwinSystem) Load1() float64 {
	d.cpuMu.Lock()
	defer d.cpuMu.Unlock()
	return d.load1
}

// ---- volumes ----

func (d *darwinSystem) Volumes() []Volume {
	out := cmdOut(4*time.Second, "df", "-kP")
	var vols []Volume
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		total, err1 := strconv.ParseInt(f[1], 10, 64)
		avail, err2 := strconv.ParseInt(f[3], 10, 64)
		if err1 != nil || err2 != nil || total <= 0 {
			continue
		}
		mount := f[5]
		include := mount == "/" || strings.HasPrefix(mount, "/System/Volumes/Data") || strings.HasPrefix(mount, "/Volumes/")
		if !include || seen[mount] {
			continue
		}
		seen[mount] = true
		label := "Macintosh HD"
		if mount != "/" {
			label = filepath.Base(mount)
		}
		vols = append(vols, Volume{Mount: mount, Label: label, FS: f[0], Total: total * 1024, Free: avail * 1024})
	}
	return vols
}

// ---- processes ----

var darwinProtectedNames = map[string]bool{
	"launchd": true, "kernel_task": true, "windowserver": true, "loginwindow": true, "dock": true,
	"finder": true, "systemuiserver": true, "mds": true, "mds_stores": true, "coreaudiod": true,
	"configd": true, "opendirectoryd": true, "securityd": true, "cfprefsd": true, "distnoted": true,
	"logd": true, "notifyd": true, "runningboardd": true, "watchdogd": true, "talagent": true,
	"controlcenter": true, "spotlight": true, "uos": true, "vigil": true,
}

func (d *darwinSystem) rawProcesses() []ProcInfo {
	out := cmdOut(4*time.Second, "ps", "-axo", "pid=,ppid=,rss=,user=,comm=")
	var list []ProcInfo
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		ppid, e2 := strconv.Atoi(f[1])
		rss, e3 := strconv.ParseInt(f[2], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || pid <= 0 {
			continue
		}
		comm := strings.Join(f[4:], " ")
		list = append(list, ProcInfo{PID: pid, PPID: ppid, Mem: rss * 1024, User: f[3], Name: filepath.Base(comm), Cmd: comm})
	}
	return list
}

func (d *darwinSystem) Processes(excludes []string) []ProcInfo {
	raw := d.rawProcesses()
	byPID := map[int]ProcInfo{}
	for _, p := range raw {
		byPID[p.PID] = p
	}
	anc := map[int]bool{1: true, d.selfPID: true}
	for pid, guard := d.selfPID, 0; pid > 0 && guard < 64; guard++ {
		p, ok := byPID[pid]
		if !ok {
			break
		}
		anc[p.PID] = true
		if p.PPID == pid || p.PID == 1 {
			break
		}
		pid = p.PPID
	}
	ex := map[string]bool{}
	for _, e := range excludes {
		ex[strings.ToLower(strings.TrimSpace(e))] = true
	}
	curUser := d.info.User
	if i := strings.LastIndex(curUser, `\`); i >= 0 {
		curUser = curUser[i+1:]
	}
	out := make([]ProcInfo, 0, len(raw))
	for _, p := range raw {
		low := strings.ToLower(p.Name)
		switch {
		case p.PID == d.selfPID:
			p.Protected, p.Reason = true, "当前程序自身"
		case anc[p.PID]:
			p.Protected, p.Reason = true, "当前程序或父进程"
		case darwinProtectedNames[low] || p.User == "root" || strings.HasPrefix(p.User, "_"):
			p.Protected, p.Reason = true, "系统关键进程"
		case ex[low]:
			p.Excluded, p.Reason = true, "已在排除名单"
		case p.User != curUser && !d.info.IsAdmin:
			p.Protected, p.Reason = true, "其他用户的进程（需要管理员）"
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

func (d *darwinSystem) Kill(pid int, force bool) error {
	if pid <= 1 {
		return errors.New("拒绝操作系统关键进程")
	}
	if pid == d.selfPID {
		return errors.New("不能结束 Vigil自身")
	}
	var target *ProcInfo
	for _, p := range d.Processes(nil) {
		if p.PID == pid {
			pp := p
			target = &pp
			break
		}
	}
	if target == nil {
		return errors.New("进程已经不存在")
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

func globDirs(pattern string) []string {
	m, _ := filepath.Glob(pattern)
	return m
}

func (d *darwinSystem) junkDefs() []junkDef {
	home := homeDir()
	caches := filepath.Join(home, "Library", "Caches")
	containers := globDirs(filepath.Join(home, "Library", "Containers", "*", "Data", "Library", "Caches"))
	defs := []junkDef{
		{
			id: "userCache", title: "用户应用缓存（~/Library/Caches）",
			desc:      "各应用生成的缓存文件，删除后应用会按需重建",
			roots:     []string{caches},
			cleanable: true,
		},
		{
			id: "userLogs", title: "用户应用日志（~/Library/Logs）",
			desc:      "应用与崩溃日志，不影响应用数据",
			roots:     []string{filepath.Join(home, "Library", "Logs")},
			cleanable: true,
		},
		{
			id: "containerCache", title: "沙盒应用缓存（Containers）",
			desc:      "沙盒应用各自 Data/Library/Caches 目录",
			roots:     containers,
			cleanable: true,
		},
		{
			id: "devCache", title: "开发工具缓存（Xcode / Homebrew / npm）",
			desc: "Xcode DerivedData、模拟器缓存、iOS DeviceSupport、Homebrew 与 npm 缓存，删除后按需重建",
			roots: []string{
				filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData"),
				filepath.Join(home, "Library", "Developer", "CoreSimulator", "Caches"),
				filepath.Join(home, "Library", "Developer", "Xcode", "iOS DeviceSupport"),
				filepath.Join(home, "Library", "Caches", "Homebrew"),
				filepath.Join(home, ".npm", "_cacache"),
			},
			cleanable: true,
		},
		{
			id: "trash", title: "废纸篓（~/.Trash）",
			desc:      "废纸篓中的文件，清空后不可恢复",
			roots:     []string{filepath.Join(home, ".Trash")},
			cleanable: true,
		},
		{
			id: "sysLogs", title: "系统日志（/Library/Logs、/var/log）",
			desc:       "系统级日志文件，长期运行会积累大量诊断日志",
			roots:      []string{"/Library/Logs", "/private/var/log"},
			needsAdmin: true, cleanable: true,
		},
	}
	return defs
}

func (d *darwinSystem) ScanJunk(progress Progress) []JunkCategory {
	defs := d.junkDefs()
	out := make([]JunkCategory, 0, len(defs))
	for i, def := range defs {
		if progress != nil {
			progress(i, len(defs), def.title)
		}
		cat := JunkCategory{ID: def.id, Title: def.title, Desc: def.desc, NeedsAdmin: def.needsAdmin, Roots: def.roots}
		cat.Bytes, cat.Files = ScanRoots(FilterExisting(def.roots))
		cat.Cleanable = def.cleanable
		if def.needsAdmin && !d.info.IsAdmin {
			cat.Cleanable = false
			cat.Note = "需要管理员权限：当前仅统计大小，以管理员身份运行后可清理"
		}
		out = append(out, cat)
	}
	if progress != nil {
		progress(len(defs), len(defs), "")
	}
	return out
}

func (d *darwinSystem) CleanJunk(ids []string, progress Progress) CleanResult {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	defs := d.junkDefs()
	var selected []junkDef
	for _, def := range defs {
		if want[def.id] && def.cleanable && (!def.needsAdmin || d.info.IsAdmin) {
			selected = append(selected, def)
		}
	}
	var res CleanResult
	for i, def := range selected {
		if progress != nil {
			progress(i, len(selected), def.title)
		}
		st := CleanRoots(FilterExisting(def.roots), CleanOpts{SkipNames: []string{".DS_Store"}})
		res.Freed += st.Freed
		res.Removed += st.Removed
		res.Errors = append(res.Errors, st.Errors...)
	}
	if progress != nil {
		progress(len(selected), len(selected), "")
	}
	return res
}

// ---- memory trim ----

func (d *darwinSystem) CleanMemory() (MemCleanResult, error) {
	before := d.Mem()
	out, err := runCmd(25*time.Second, "purge")
	if err != nil {
		if out != "" {
			return MemCleanResult{}, fmt.Errorf("内存整理（purge）失败：%s", firstLine(out))
		}
		return MemCleanResult{}, fmt.Errorf("内存整理（purge）失败：%v（可能需要管理员权限）", err)
	}
	time.Sleep(300 * time.Millisecond)
	after := d.Mem()
	res := MemCleanResult{BeforeAvail: before.Available, AfterAvail: after.Available}
	if after.Available > before.Available {
		res.Released = after.Available - before.Available
	}
	res.Detail = "已执行 purge 回收非活跃内存页"
	return res, nil
}

// ---- defaults helpers ----

func defaultsRead(domain, key string) (string, bool) {
	out, err := runCmd(3*time.Second, "defaults", "read", domain, key)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(out), true
}

func defaultsBool(domain, key string) bool {
	v, ok := defaultsRead(domain, key)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func defaultsInt(domain, key string) (int, bool) {
	v, ok := defaultsRead(domain, key)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, false
	}
	return n, true
}

func defaultsWrite(domain, key string, args ...string) error {
	a := append([]string{"write", domain, key}, args...)
	_, err := runCmd(4*time.Second, "defaults", a...)
	return err
}

func defaultsWriteBool(domain, key string, v bool) error {
	s := "false"
	if v {
		s = "true"
	}
	return defaultsWrite(domain, key, "-bool", s)
}

func defaultsWriteInt(domain, key string, v int) error {
	return defaultsWrite(domain, key, "-int", strconv.Itoa(v))
}

func defaultsWriteFloat(domain, key string, v string) error {
	return defaultsWrite(domain, key, "-float", v)
}

// ---- tweaks ----

func (d *darwinSystem) keepAwakeRead() (bool, string) {
	d.caffMu.Lock()
	on := d.caffOn
	d.caffMu.Unlock()
	if on {
		return true, "演示模式已开启：caffeinate 正在阻止息屏与休眠"
	}
	return false, "演示、投屏或长时间运行时阻止息屏与系统休眠（仅当前会话）"
}

func (d *darwinSystem) keepAwakeSet(on bool) error {
	d.caffMu.Lock()
	if on {
		if !d.caffOn {
			cmd := exec.Command("/usr/bin/caffeinate", "-d", "-i", "-s")
			if err := cmd.Start(); err != nil {
				d.caffMu.Unlock()
				return fmt.Errorf("启动 caffeinate 失败：%w", err)
			}
			d.caffCmd = cmd
			d.caffOn = true
		}
	} else {
		if d.caffCmd != nil && d.caffCmd.Process != nil {
			_ = d.caffCmd.Process.Kill()
		}
		d.caffCmd = nil
		d.caffOn = false
	}
	d.caffMu.Unlock()
	d.store.Set("session.keepawake", on)
	return nil
}

func (d *darwinSystem) Tweaks() []Tweak {
	tapDomains := []string{"com.apple.AppleMultitouchTrackpad", "com.apple.driver.AppleBluetoothMultitouch.trackpad"}
	tweaks := []Tweak{
		{
			ID: "keepawake", Title: "演示模式：阻止息屏与休眠",
			Desc: "演示、投屏或长时间运行时通过 caffeinate 保持屏幕与系统唤醒", Category: "性能与电源",
			Scope: "仅当前会话", Session: true, Available: true,
			Read: d.keepAwakeRead, Set: d.keepAwakeSet,
		},
		{
			ID: "tapClick", Title: "触摸板轻点即点击",
			Desc: "开启触摸板 Tapping，轻点一下等于按下左键，不用用力按压", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				on := defaultsBool(tapDomains[0], "Clicking") || defaultsBool(tapDomains[1], "Clicking")
				if on {
					return true, "触摸板轻点即点击已开启"
				}
				return false, "将开启触摸板轻点点击（内置与蓝牙触摸板同时生效）"
			},
			Set: func(on bool) error {
				for _, dom := range tapDomains {
					if err := defaultsWriteBool(dom, "Clicking", on); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			ID: "reduceEffects", Title: "减少透明度与动态效果",
			Desc: "开启辅助功能里的「降低透明度」与「减弱动态效果」，界面切换更利落、更省电", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				on := defaultsBool("com.apple.universalaccess", "reduceTransparency") && defaultsBool("com.apple.universalaccess", "reduceMotion")
				if on {
					return true, "已降低透明度并减弱动态效果"
				}
				return false, "将开启「降低透明度」与「减弱动态效果」"
			},
			Set: func(on bool) error {
				if err := defaultsWriteBool("com.apple.universalaccess", "reduceTransparency", on); err != nil {
					return err
				}
				return defaultsWriteBool("com.apple.universalaccess", "reduceMotion", on)
			},
		},
		{
			ID: "finderExt", Title: "Finder：显示所有文件扩展名",
			Desc: "始终显示 .app / .pdf / .zip 等扩展名，避免误开同名文件", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				if defaultsBool("NSGlobalDomain", "AppleShowAllExtensions") {
					return true, "Finder 已显示所有文件扩展名"
				}
				return false, "将让 Finder 始终显示文件扩展名（会重启 Finder）"
			},
			Set: func(on bool) error {
				if err := defaultsWriteBool("NSGlobalDomain", "AppleShowAllExtensions", on); err != nil {
					return err
				}
				_, _ = runCmd(3*time.Second, "killall", "Finder")
				return nil
			},
		},
		{
			ID: "finderHidden", Title: "Finder：显示隐藏文件",
			Desc: "显示以点开头的隐藏文件与目录，调试配置与开发目录更方便", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				if defaultsBool("com.apple.finder", "AppleShowAllFiles") {
					return true, "Finder 已显示隐藏文件"
				}
				return false, "将让 Finder 显示隐藏文件（会重启 Finder）"
			},
			Set: func(on bool) error {
				if err := defaultsWriteBool("com.apple.finder", "AppleShowAllFiles", on); err != nil {
					return err
				}
				_, _ = runCmd(3*time.Second, "killall", "Finder")
				return nil
			},
		},
		{
			ID: "finderPath", Title: "Finder：标题栏显示完整路径",
			Desc: "Finder 窗口标题显示当前目录的完整 POSIX 路径", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				if defaultsBool("com.apple.finder", "_FXShowPosixPathInTitle") {
					return true, "Finder 标题栏已显示完整路径"
				}
				return false, "将在 Finder 标题栏显示完整路径（会重启 Finder）"
			},
			Set: func(on bool) error {
				if err := defaultsWriteBool("com.apple.finder", "_FXShowPosixPathInTitle", on); err != nil {
					return err
				}
				_, _ = runCmd(3*time.Second, "killall", "Finder")
				return nil
			},
		},
		{
			ID: "dockHide", Title: "Dock 自动隐藏",
			Desc: "Dock 仅在鼠标移到屏幕边缘时出现，给窗口腾出更多空间", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				if defaultsBool("com.apple.dock", "autohide") {
					return true, "Dock 已自动隐藏"
				}
				return false, "将开启 Dock 自动隐藏（会重启 Dock）"
			},
			Set: func(on bool) error {
				if err := defaultsWriteBool("com.apple.dock", "autohide", on); err != nil {
					return err
				}
				_, _ = runCmd(3*time.Second, "killall", "Dock")
				return nil
			},
		},
		{
			ID: "animations", Title: "关闭窗口与菜单动画",
			Desc: "关闭窗口打开/关闭动画并缩短窗口缩放耗时，窗口与菜单响应更快", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				anim := defaultsBool("NSGlobalDomain", "NSAutomaticWindowAnimationsEnabled")
				v, ok := defaultsRead("NSGlobalDomain", "NSWindowResizeTime")
				if !anim && ok && strings.HasPrefix(v, "0.001") {
					return true, "窗口与菜单动画已关闭，响应更直接"
				}
				return false, "将关闭窗口动画并把缩放耗时设为 0.001 秒"
			},
			Set: func(on bool) error {
				if err := defaultsWriteBool("NSGlobalDomain", "NSAutomaticWindowAnimationsEnabled", !on); err != nil {
					return err
				}
				if on {
					return defaultsWriteFloat("NSGlobalDomain", "NSWindowResizeTime", "0.001")
				}
				return defaultsWriteFloat("NSGlobalDomain", "NSWindowResizeTime", "0.2")
			},
		},
		{
			ID: "keyRepeat", Title: "加快键盘重复速度",
			Desc: "把按键重复间隔调到最快档，按住方向键/退格键移动更快", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				kr, ok1 := defaultsInt("NSGlobalDomain", "KeyRepeat")
				ir, ok2 := defaultsInt("NSGlobalDomain", "InitialKeyRepeat")
				if ok1 && ok2 && kr > 0 && kr <= 2 && ir <= 15 {
					return true, fmt.Sprintf("键盘重复速度已加快（KeyRepeat=%d, InitialKeyRepeat=%d）", kr, ir)
				}
				return false, "将把键盘重复间隔设为最快档（会注销或重开应用后生效）"
			},
			Set: func(on bool) error {
				kr, ir := 2, 15
				if !on {
					kr, ir = 6, 25
				}
				if err := defaultsWriteInt("NSGlobalDomain", "KeyRepeat", kr); err != nil {
					return err
				}
				return defaultsWriteInt("NSGlobalDomain", "InitialKeyRepeat", ir)
			},
		},
	}
	return tweaks
}

// ---- autostart ----

func plistLabel(path string) string {
	if out, err := runCmd(3*time.Second, "plutil", "-extract", "Label", "raw", "-o", "-", path); err == nil && out != "" {
		return out
	}
	base := filepath.Base(path)
	base = strings.TrimSuffix(base, ".vigildisabled")
	base = strings.TrimSuffix(base, ".plist")
	return base
}

func plistProgram(path string) string {
	prog := cmdOut(3*time.Second, "plutil", "-extract", "Program", "raw", "-o", "-", path)
	if prog == "" {
		prog = cmdOut(3*time.Second, "plutil", "-extract", "ProgramArguments.0", "raw", "-o", "-", path)
	}
	return prog
}

func (d *darwinSystem) launchDirs() []struct {
	kind, dir, source string
	needsAdmin        bool
} {
	home := homeDir()
	return []struct {
		kind, dir, source string
		needsAdmin        bool
	}{
		{"launch:user", filepath.Join(home, "Library", "LaunchAgents"), "当前用户 · LaunchAgents", false},
		{"launch:system", "/Library/LaunchAgents", "所有用户 · LaunchAgents", true},
		{"launch:system", "/Library/LaunchDaemons", "所有用户 · LaunchDaemons", true},
	}
}

func (d *darwinSystem) Autostart() []AutoItem {
	var items []AutoItem
	for _, ld := range d.launchDirs() {
		entries, err := os.ReadDir(ld.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			low := strings.ToLower(name)
			if e.IsDir() || (!strings.HasSuffix(low, ".plist") && !strings.HasSuffix(low, ".plist.vigildisabled")) {
				continue
			}
			disabled := strings.HasSuffix(low, ".plist.vigildisabled")
			path := filepath.Join(ld.dir, name)
			label := plistLabel(path)
			it := AutoItem{
				ID: ld.kind + ":" + label, Name: label, Cmd: plistProgram(path),
				Source: ld.source, Location: path, Enabled: !disabled, NeedsAdmin: ld.needsAdmin, Kind: ld.kind, Key: path,
			}
			if disabled {
				it.Note = "已由 Vigil禁用"
			}
			if ld.needsAdmin {
				it.Note = "系统级启动项（仅展示，需要管理员权限修改）"
			}
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Enabled != items[j].Enabled {
			return items[i].Enabled
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	return items
}

func (d *darwinSystem) SetAutostart(item AutoItem, enabled bool) error {
	if item.Kind != "launch:user" {
		return errors.New("系统级 LaunchAgents / LaunchDaemons 仅展示，请在 系统设置 → 通用 → 登录项 或终端中用 launchctl 管理")
	}
	path := item.Key
	if enabled {
		if strings.HasSuffix(strings.ToLower(path), ".vigildisabled") {
			target := path[:len(path)-len(".vigildisabled")]
			if err := os.Rename(path, target); err != nil {
				return err
			}
			_, _ = runCmd(4*time.Second, "launchctl", "bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), target)
		}
		return nil
	}
	if strings.HasSuffix(strings.ToLower(path), ".vigildisabled") {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return errors.New("启动项文件已不存在")
	}
	_, _ = runCmd(4*time.Second, "launchctl", "bootout", fmt.Sprintf("gui/%d", os.Getuid()), path)
	return os.Rename(path, path+".vigildisabled")
}

// ---- diagnostics ----

func (d *darwinSystem) Diagnostics() []DiagItem {
	has := func(name string) bool {
		_, err := exec.LookPath(name)
		return err == nil
	}
	return []DiagItem{
		{Name: "内存 / CPU 采样", OK: true, Detail: "vm_stat / hw.memsize / top 采样"},
		{Name: "内存整理", OK: has("purge"), Detail: "调用系统 purge 回收非活跃内存页；若提示权限不足请以管理员身份运行"},
		{Name: "垃圾清理", OK: true, Detail: "用户库缓存、日志、开发缓存与废纸篓可直接清理；/Library/Logs、/var/log 需管理员"},
		{Name: "偏好优化", OK: has("defaults"), Detail: "通过 defaults 写入用户偏好（Finder / Dock / 触摸板 / 键盘），重启对应组件即时生效"},
		{Name: "演示模式", OK: has("caffeinate"), Detail: "caffeinate -d -i -s 阻止息屏与休眠"},
		{Name: "进程管理", OK: has("ps"), Detail: "ps 枚举 + SIGTERM/SIGKILL；系统关键进程与 root 进程受保护"},
		{Name: "开机自启", OK: has("launchctl"), Detail: "~/Library/LaunchAgents 可开关；系统级 LaunchAgents/Daemons 仅展示"},
		{Name: "系统托盘", OK: true, Detail: "NSGo 原生系统托盘（关闭窗口收进托盘常驻）"},
	}
}

func (d *darwinSystem) Advice() string {
	adv := "macOS 优化基于用户级 defaults、launchctl、caffeinate 与缓存清理，不需要关闭 SIP。部分目录（如其他应用的容器）受「完全磁盘访问权限」限制，如扫描结果偏小，可在 系统设置 → 隐私与安全性 → 完全磁盘访问权限 中勾选本应用后重新扫描。"
	if !d.info.IsAdmin {
		adv += " 当前账号不在管理员组：系统级日志与 LaunchDaemons 仅统计展示。"
	}
	return adv
}
