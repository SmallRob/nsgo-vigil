//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	psapi    = windows.NewLazySystemDLL("psapi.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")

	procGlobalMemoryStatusEx    = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes          = kernel32.NewProc("GetSystemTimes")
	procGetPerformanceInfo      = psapi.NewProc("GetPerformanceInfo")
	procEmptyWorkingSet         = psapi.NewProc("EmptyWorkingSet")
	procGetProcessMemoryInfo    = psapi.NewProc("GetProcessMemoryInfo")
	procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")
	procSendMessageTimeoutW     = user32.NewProc("SendMessageTimeoutW")
	procSystemParametersInfoW   = user32.NewProc("SystemParametersInfoW")
)

type winSystem struct {
	info    Info
	store   *Store
	cfgDir  string
	selfPID int

	mu         sync.Mutex
	lastIdle   uint64
	lastKernel uint64
	lastUser   uint64
	haveTimes  bool

	kaMu     sync.Mutex
	kaCancel chan struct{}
	kaOn     bool
}

// New creates the platform system for the current OS.
func New(configDir string) System {
	return newWinSystem(configDir)
}

func newWinSystem(configDir string) *winSystem {
	_ = os.MkdirAll(configDir, 0o755)
	w := &winSystem{
		cfgDir:  configDir,
		store:   OpenStore(filepath.Join(configDir, "platform-state.json")),
		selfPID: os.Getpid(),
	}
	w.info = w.collectInfo()
	// Session-level tweaks the user had on last run are restored.
	var want bool
	if w.store.Get("session.keepawake", &want) && want {
		_ = w.keepAwakeSet(true)
	}
	return w
}

func (w *winSystem) Info() Info { return w.info }

func (w *winSystem) SampleInterval() time.Duration { return time.Second }

func (w *winSystem) Close() {
	w.kaMu.Lock()
	if w.kaCancel != nil {
		close(w.kaCancel)
		w.kaCancel = nil
	}
	w.kaMu.Unlock()
}

func (w *winSystem) collectInfo() Info {
	host, _ := os.Hostname()
	user := os.Getenv("USERNAME")
	if u, err := os.UserHomeDir(); err == nil && u != "" && user == "" {
		user = filepath.Base(u)
	}
	if up := os.Getenv("USERPROFILE"); up != "" {
		user = filepath.Base(up)
	}
	domain := os.Getenv("USERDOMAIN")
	if domain != "" {
		user = domain + `\` + user
	}
	isAdmin := false
	if tok := windows.GetCurrentProcessToken(); tok.IsElevated() {
		isAdmin = true
	}
	// OS name from the registry.
	product, display, build, ubr := "Windows", "", "", ""
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		product, _, _ = k.GetStringValue("ProductName")
		display, _, _ = k.GetStringValue("DisplayVersion")
		build, _, _ = k.GetStringValue("CurrentBuildNumber")
		if v, _, e := k.GetIntegerValue("UBR"); e == nil {
			ubr = fmt.Sprintf("%d", v)
		}
		_ = k.Close()
	}
	if product == "" {
		product = "Windows"
	}
	osName := product
	if display != "" {
		osName += " " + display
	}
	if build != "" {
		osName += " (Build " + build
		if ubr != "" {
			osName += "." + ubr
		}
		osName += ")"
	}
	// CPU model.
	cpuModel := ""
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		cpuModel, _, _ = k.GetStringValue("ProcessorNameString")
		_ = k.Close()
	}
	cpuModel = strings.TrimSpace(cpuModel)
	memTotal := w.Mem().Total
	platform := "Windows"
	low := strings.ToLower(product)
	if strings.Contains(low, "server") {
		platform = "Windows Server"
	}
	session := os.Getenv("SESSIONNAME")
	if session == "" {
		session = "Console"
	}
	desktop := "Windows 桌面会话"
	if strings.Contains(low, "server") {
		desktop = "Windows Server 会话"
	}
	return Info{
		OS:        "windows",
		Platform:  platform,
		OSName:    osName,
		Version:   display,
		Kernel:    "Build " + build + "." + ubr,
		Arch:      runtime.GOARCH,
		Hostname:  host,
		User:      user,
		IsAdmin:   isAdmin,
		Desktop:   desktop,
		Session:   session,
		CPUModel:  cpuModel,
		Cores:     runtime.NumCPU(),
		MemTotal:  memTotal,
		ConfigDir: w.cfgDir,
	}
}

// ---- memory & CPU ----

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type performanceInformation struct {
	CB                uint32
	CommitTotal       uintptr
	CommitLimit       uintptr
	CommitPeak        uintptr
	PhysicalTotal     uintptr
	PhysicalAvailable uintptr
	SystemCache       uintptr
	KernelTotal       uintptr
	KernelPaged       uintptr
	KernelNonpaged    uintptr
	PageSize          uintptr
	HandleCount       uintptr
	ProcessCount      uintptr
	ThreadCount       uintptr
}

func (w *winSystem) Mem() MemInfo {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	var mi MemInfo
	if r != 0 {
		mi.Total = int64(ms.TotalPhys)
		mi.Available = int64(ms.AvailPhys)
		mi.CommitMax = int64(ms.TotalPageFile)
		mi.CommitUsed = int64(ms.TotalPageFile - ms.AvailPageFile)
		mi.SwapTotal = int64(ms.TotalPageFile)
		mi.SwapFree = int64(ms.AvailPageFile)
	}
	var pi performanceInformation
	pi.CB = uint32(unsafe.Sizeof(pi))
	if r2, _, _ := procGetPerformanceInfo.Call(uintptr(unsafe.Pointer(&pi)), uintptr(pi.CB)); r2 != 0 && pi.PageSize > 0 {
		mi.Cached = int64(pi.SystemCache) * int64(pi.PageSize)
	}
	if mi.Available > mi.Total {
		mi.Available = mi.Total
	}
	return mi
}

func filetimeToUint64(ft windows.Filetime) uint64 {
	return uint64(ft.LowDateTime) | uint64(ft.HighDateTime)<<32
}

func (w *winSystem) CPU() float64 {
	var idle, kernel, user windows.Filetime
	r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return 0
	}
	i, k, u := filetimeToUint64(idle), filetimeToUint64(kernel), filetimeToUint64(user)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.haveTimes {
		w.lastIdle, w.lastKernel, w.lastUser, w.haveTimes = i, k, u, true
		return 0
	}
	di, dk, du := i-w.lastIdle, k-w.lastKernel, u-w.lastUser
	w.lastIdle, w.lastKernel, w.lastUser = i, k, u
	total := dk + du
	if total == 0 || di > total {
		return 0
	}
	pct := float64(total-di) / float64(total) * 100
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}

func (w *winSystem) Load1() float64 { return 0 }

// ---- volumes ----

func (w *winSystem) Volumes() []Volume {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []Volume
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(p) != windows.DRIVE_FIXED {
			continue
		}
		var freeAvail, total, totalFree uint64
		if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &total, &totalFree); err != nil || total == 0 {
			continue
		}
		var volBuf [261]uint16
		var fsBuf [261]uint16
		var serial, maxComp, flags uint32
		label, fsname := "", ""
		if err := windows.GetVolumeInformation(p, &volBuf[0], uint32(len(volBuf)), &serial, &maxComp, &flags, &fsBuf[0], uint32(len(fsBuf))); err == nil {
			label = windows.UTF16ToString(volBuf[:])
			fsname = windows.UTF16ToString(fsBuf[:])
		}
		out = append(out, Volume{Mount: root, Label: label, FS: fsname, Total: int64(total), Free: int64(totalFree)})
	}
	return out
}

// ---- processes ----

var winProtectedNames = map[string]bool{
	"system": true, "system idle process": true, "registry": true, "memory compression": true,
	"secure system": true, "smss.exe": true, "csrss.exe": true, "wininit.exe": true, "services.exe": true,
	"lsass.exe": true, "lsaiso.exe": true, "winlogon.exe": true, "fontdrvhost.exe": true, "dwm.exe": true,
	"svchost.exe": true, "spoolsv.exe": true, "explorer.exe": true, "sihost.exe": true, "logonui.exe": true,
	"taskhostw.exe": true, "dllhost.exe": true, "searchhost.exe": true, "startmenuexperiencehost.exe": true,
	"uos.exe": true, "vigil.exe": true,
}

type rawProc struct {
	pid, ppid int
	name      string
	mem       int64
	user      string
}

func (w *winSystem) rawProcesses() []rawProc {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil
	}
	var out []rawProc
	for {
		name := windows.UTF16ToString(pe.ExeFile[:])
		rp := rawProc{pid: int(pe.ProcessID), ppid: int(pe.ParentProcessID), name: name}
		if rp.pid > 4 {
			h, oerr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, uint32(rp.pid))
			if oerr != nil {
				h, oerr = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(rp.pid))
			}
			if oerr == nil {
				var pmc processMemoryCounters
				pmc.Cb = uint32(unsafe.Sizeof(pmc))
				if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.Cb)); r != 0 {
					rp.mem = int64(pmc.WorkingSetSize)
				}
				rp.user = processOwner(h)
				windows.CloseHandle(h)
			}
		}
		out = append(out, rp)
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return out
}

type processMemoryCounters struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

func processOwner(h windows.Handle) string {
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return ""
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil || tu == nil {
		return ""
	}
	acct, domain, _, err := tu.User.Sid.LookupAccount("")
	if err != nil {
		return ""
	}
	if domain != "" {
		return domain + `\` + acct
	}
	return acct
}

func (w *winSystem) Processes(excludes []string) []ProcInfo {
	raw := w.rawProcesses()
	byPID := make(map[int]rawProc, len(raw))
	for _, r := range raw {
		byPID[r.pid] = r
	}
	// ancestor chain of this process
	anc := map[int]bool{1: true, w.selfPID: true}
	for pid, guard := w.selfPID, 0; pid > 0 && guard < 64; guard++ {
		rp, ok := byPID[pid]
		if !ok {
			break
		}
		anc[rp.pid] = true
		if rp.ppid == pid || rp.pid == 1 {
			break
		}
		pid = rp.ppid
	}
	ex := map[string]bool{}
	for _, e := range excludes {
		ex[strings.ToLower(strings.TrimSpace(e))] = true
	}
	out := make([]ProcInfo, 0, len(raw))
	for _, rp := range raw {
		if rp.pid == 0 {
			continue
		}
		p := ProcInfo{PID: rp.pid, PPID: rp.ppid, Name: rp.name, Mem: rp.mem, User: rp.user, Cmd: rp.name}
		low := strings.ToLower(rp.name)
		switch {
		case rp.pid == w.selfPID:
			p.Protected, p.Reason = true, "当前程序自身"
		case anc[rp.pid]:
			p.Protected, p.Reason = true, "当前程序或父进程"
		case winProtectedNames[low] || rp.pid <= 4:
			p.Protected, p.Reason = true, "系统关键进程"
		case ex[low]:
			p.Excluded, p.Reason = true, "已在排除名单"
		case rp.user != "" && !w.info.IsAdmin && !sameUser(rp.user, w.info.User):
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

func sameUser(a, b string) bool {
	base := func(s string) string {
		s = strings.ToLower(strings.ReplaceAll(s, "/", `\`))
		if i := strings.LastIndex(s, `\`); i >= 0 {
			return s[i+1:]
		}
		return s
	}
	return base(a) == base(b)
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == 259 // STILL_ACTIVE
}

func (w *winSystem) Kill(pid int, force bool) error {
	if pid <= 4 {
		return errors.New("拒绝操作系统关键进程")
	}
	if pid == w.selfPID {
		return errors.New("不能结束 Vigil自身")
	}
	var target *ProcInfo
	for _, p := range w.Processes(nil) {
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
	if !force {
		_, _ = runCmd(6*time.Second, "taskkill", "/PID", fmt.Sprintf("%d", pid), "/T")
		time.Sleep(650 * time.Millisecond)
		if !processAlive(pid) {
			return nil
		}
		return ErrStillAlive
	}
	out, err := runCmd(8*time.Second, "taskkill", "/F", "/PID", fmt.Sprintf("%d", pid), "/T")
	if err == nil {
		return nil
	}
	// Fallback to TerminateProcess directly.
	h, oerr := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if oerr == nil {
		defer windows.CloseHandle(h)
		if terr := windows.TerminateProcess(h, 1); terr == nil {
			return nil
		}
	}
	if out != "" {
		return fmt.Errorf("%v：%s", err, out)
	}
	return err
}

// ---- junk scanning / cleaning ----

func fixedDriveRoots() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var roots []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(p) == windows.DRIVE_FIXED {
			roots = append(roots, root)
		}
	}
	return roots
}

func dedupePaths(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range in {
		if p == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(p))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, filepath.Clean(p))
	}
	return out
}

// currentUserSID returns the SID of the process token user.
func currentUserSID() string {
	tok := windows.GetCurrentProcessToken()
	tu, err := tok.GetTokenUser()
	if err != nil || tu == nil {
		return ""
	}
	return tu.User.Sid.String()
}

// recycleBinDirs lists the current user's Recycle Bin folders on fixed drives.
// The Shell API (SHQueryRecycleBin) can take minutes on a large bin and block
// the UI, so the bin is inspected directly: every deleted item is a pair of
// "$I<id>" (metadata) and "$R<id>" (data) files in $Recycle.Bin\<SID>.
func recycleBinDirs() []string {
	sid := currentUserSID()
	if sid == "" {
		return nil
	}
	var dirs []string
	for _, root := range fixedDriveRoots() {
		dir := filepath.Join(root, "$Recycle.Bin", sid)
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func queryRecycleBin() (int64, int) {
	var total int64
	var files int
	for _, dir := range recycleBinDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(strings.ToLower(name), "$r") {
				continue
			}
			p := filepath.Join(dir, name)
			if e.IsDir() {
				b, n := walkSize(p)
				total += b
				files += n
			} else if info, ierr := e.Info(); ierr == nil && info.Mode().IsRegular() {
				total += info.Size()
				files++
			}
		}
	}
	return total, files
}

func emptyRecycleBin() (int64, int, []string) {
	var freed int64
	var removed int
	var errs []string
	for _, dir := range recycleBinDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			low := strings.ToLower(name)
			if !strings.HasPrefix(low, "$r") && !strings.HasPrefix(low, "$i") {
				continue
			}
			p := filepath.Join(dir, name)
			if e.IsDir() {
				b, n := walkSize(p)
				if rerr := os.RemoveAll(p); rerr != nil {
					addErr(&errs, rerr)
					continue
				}
				freed += b
				removed += n
				continue
			}
			info, _ := e.Info()
			if rerr := os.Remove(p); rerr != nil {
				addErr(&errs, rerr)
				continue
			}
			if strings.HasPrefix(low, "$r") && info != nil {
				freed += info.Size()
				removed++
			}
		}
	}
	return freed, removed, errs
}

func (w *winSystem) envDir(kind string) string {
	switch kind {
	case "local":
		return os.Getenv("LOCALAPPDATA")
	case "programdata":
		return os.Getenv("ProgramData")
	case "sysroot":
		return os.Getenv("SystemRoot")
	}
	return ""
}

func (w *winSystem) junkDefs() []junkDef {
	home := homeDir()
	local := os.Getenv("LOCALAPPDATA")
	roaming := os.Getenv("APPDATA")
	sysroot := os.Getenv("SystemRoot")
	if local == "" {
		local = filepath.Join(home, "AppData", "Local")
	}
	if roaming == "" {
		roaming = filepath.Join(home, "AppData", "Roaming")
	}
	if sysroot == "" {
		sysroot = `C:\Windows`
	}
	browserRoots := []string{
		filepath.Join(local, `Microsoft\Edge\User Data\Default\Cache`),
		filepath.Join(local, `Microsoft\Edge\User Data\Default\Code Cache`),
		filepath.Join(local, `Microsoft\Edge\User Data\Default\GPUCache`),
		filepath.Join(local, `Google\Chrome\User Data\Default\Cache`),
		filepath.Join(local, `Google\Chrome\User Data\Default\Code Cache`),
		filepath.Join(local, `Google\Chrome\User Data\Default\GPUCache`),
	}
	firefoxGlob, _ := filepath.Glob(filepath.Join(local, `Mozilla\Firefox\Profiles\*\cache2`))
	firefoxGlob2, _ := filepath.Glob(filepath.Join(roaming, `Mozilla\Firefox\Profiles\*\cache2`))
	browserRoots = append(browserRoots, firefoxGlob...)
	browserRoots = append(browserRoots, firefoxGlob2...)

	explorerDir := filepath.Join(local, `Microsoft\Windows\Explorer`)
	thumbScan := func() (int64, int) {
		var b int64
		var n int
		entries, err := os.ReadDir(explorerDir)
		if err != nil {
			return 0, 0
		}
		for _, e := range entries {
			low := strings.ToLower(e.Name())
			if strings.HasPrefix(low, "thumbcache_") || strings.HasPrefix(low, "iconcache_") {
				if info, ierr := e.Info(); ierr == nil && info.Mode().IsRegular() {
					b += info.Size()
					n++
				}
			}
		}
		return b, n
	}
	thumbClean := func() (int64, int, []string) {
		var freed int64
		var removed int
		var errs []string
		entries, err := os.ReadDir(explorerDir)
		if err != nil {
			return 0, 0, nil
		}
		for _, e := range entries {
			low := strings.ToLower(e.Name())
			if !strings.HasPrefix(low, "thumbcache_") && !strings.HasPrefix(low, "iconcache_") {
				continue
			}
			if e.IsDir() || isLinkLike(e) {
				continue
			}
			info, ierr := e.Info()
			if ierr != nil {
				continue
			}
			p := filepath.Join(explorerDir, e.Name())
			if rerr := os.Remove(p); rerr == nil {
				freed += info.Size()
				removed++
			} else {
				// Locked by Explorer: try scheduling deletion on reboot.
				if mErr := moveFileOnReboot(p); mErr == nil {
					freed += info.Size()
					removed++
				} else {
					addErr(&errs, rerr)
				}
			}
		}
		return freed, removed, errs
	}

	userTemp := dedupePaths([]string{os.TempDir(), filepath.Join(local, "Temp")})
	if sysroot != "" {
		if w.info.IsAdmin {
			userTemp = append(userTemp, filepath.Join(sysroot, "Temp"))
		}
	}
	defs := []junkDef{
		{
			id: "wintemp", title: "系统与用户临时文件",
			desc:      "临时目录里的残留文件（跳过 30 分钟内新建的文件，避免影响正在进行的安装）",
			roots:     userTemp,
			minAge:    30 * time.Minute,
			cleanable: true,
			note:      "",
			skipNames: []string{"vigil"},
		},
		{
			id: "recycle", title: "回收站",
			desc:      "已删除但仍在回收站里的文件，清空后不可恢复",
			cleanable: true,
			scan:      func() (int64, int) { return queryRecycleBin() },
			clean:     func() (int64, int, []string) { return emptyRecycleBin() },
		},
		{
			id: "thumbs", title: "缩略图与图标缓存",
			desc:      "资源管理器生成的图片/视频缩略图与图标缓存，删除后按需自动重建",
			cleanable: true,
			roots:     []string{explorerDir},
			scan:      thumbScan,
			clean:     thumbClean,
		},
		{
			id: "browsers", title: "浏览器缓存（Edge / Chrome / Firefox）",
			desc:      "网页缓存、代码缓存与 GPU 缓存，清理后首次打开网页略慢",
			roots:     browserRoots,
			cleanable: true,
		},
		{
			id: "crash", title: "崩溃转储与错误报告",
			desc: "程序崩溃留下的 dump 与 Windows 错误报告归档",
			roots: append([]string{
				filepath.Join(local, "CrashDumps"),
				filepath.Join(local, `Microsoft\Windows\WER\ReportArchive`),
				filepath.Join(local, `Microsoft\Windows\WER\ReportQueue`),
				filepath.Join(roaming, `Microsoft\Windows\WER\ReportArchive`),
			}, adminOnly(w, filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\WER\ReportArchive`), filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\WER\ReportQueue`))...),
			cleanable: true,
		},
		{
			id: "wu", title: "Windows 更新下载缓存",
			desc:       "已下载的更新安装包（SoftwareDistribution\\Download 等），删除后系统会按需重新下载",
			roots:      []string{filepath.Join(sysroot, `SoftwareDistribution\Download`), filepath.Join(sysroot, `SoftwareDistribution\DeliveryOptimization`)},
			needsAdmin: true, cleanable: true,
		},
		{
			id: "prefetch", title: "预读取文件（Prefetch）",
			desc:       "系统启动与程序启动的预读取数据，清理后首次启动略慢，系统会自动重建",
			roots:      []string{filepath.Join(sysroot, "Prefetch")},
			needsAdmin: true, cleanable: true,
		},
		{
			id: "iis", title: "IIS 访问日志（Windows Server）",
			desc:       "IIS 站点访问日志，长期运行会占用大量系统盘空间",
			roots:      []string{`C:\inetpub\logs\LogFiles`},
			needsAdmin: true, cleanable: true,
		},
		{
			id: "dump", title: "系统内存转储文件",
			desc:       "蓝屏/崩溃时写入的内核转储（Minidump、MEMORY.DMP），单文件可达数 GB",
			roots:      []string{filepath.Join(sysroot, "Minidump"), filepath.Join(sysroot, "MEMORY.DMP")},
			needsAdmin: true, cleanable: true,
		},
	}
	return defs
}

// adminOnly returns the given paths only when the process is elevated, so a
// non-admin scan does not count files it could never delete.
func adminOnly(w *winSystem, paths ...string) []string {
	if w.info.IsAdmin {
		return paths
	}
	return nil
}

func moveFileOnReboot(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
}

func (w *winSystem) ScanJunk(progress Progress) []JunkCategory {
	defs := w.junkDefs()
	out := make([]JunkCategory, len(defs))
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	if progress != nil {
		progress(0, len(defs), "并行扫描各类垃圾…")
	}
	for i, d := range defs {
		wg.Add(1)
		go func(idx int, d junkDef) {
			defer wg.Done()
			cat := JunkCategory{ID: d.id, Title: d.title, Desc: d.desc, NeedsAdmin: d.needsAdmin, Note: d.note, Roots: d.roots}
			if d.scan != nil {
				cat.Bytes, cat.Files = d.scan()
			} else {
				cat.Bytes, cat.Files = ScanRoots(FilterExisting(d.roots))
			}
			cat.Cleanable = d.cleanable
			if d.needsAdmin && !w.info.IsAdmin {
				cat.Cleanable = false
				cat.Note = "需要管理员权限：当前仅统计大小，以管理员身份运行后可清理"
			}
			out[idx] = cat
			mu.Lock()
			done++
			n := done
			mu.Unlock()
			if progress != nil {
				progress(n, len(defs), "已完成："+d.title)
			}
		}(i, d)
	}
	wg.Wait()
	if progress != nil {
		progress(len(defs), len(defs), "")
	}
	return out
}

func (w *winSystem) CleanJunk(ids []string, progress Progress) CleanResult {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	defs := w.junkDefs()
	var res CleanResult
	selected := make([]junkDef, 0, len(defs))
	for _, d := range defs {
		if want[d.id] && d.cleanable && (!d.needsAdmin || w.info.IsAdmin) {
			selected = append(selected, d)
		}
	}
	for i, d := range selected {
		if progress != nil {
			progress(i, len(selected), d.title)
		}
		if d.clean != nil {
			freed, removed, errs := d.clean()
			res.Freed += freed
			res.Removed += removed
			res.Errors = append(res.Errors, errs...)
			continue
		}
		st := CleanRoots(FilterExisting(d.roots), CleanOpts{MinAge: d.minAge, SkipNames: d.skipNames})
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

func (w *winSystem) CleanMemory() (MemCleanResult, error) {
	before := w.Mem()
	procs := w.rawProcesses()
	trimmed := 0
	for _, p := range procs {
		if p.pid <= 4 {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_SET_QUOTA, false, uint32(p.pid))
		if err != nil {
			h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_SET_QUOTA, false, uint32(p.pid))
			if err != nil {
				continue
			}
		}
		r, _, _ := procEmptyWorkingSet.Call(uintptr(h))
		windows.CloseHandle(h)
		if r != 0 {
			trimmed++
		}
	}
	time.Sleep(350 * time.Millisecond)
	after := w.Mem()
	res := MemCleanResult{BeforeAvail: before.Available, AfterAvail: after.Available, Processes: trimmed}
	if after.Available > before.Available {
		res.Released = after.Available - before.Available
	}
	res.Detail = fmt.Sprintf("已整理 %d 个进程的工作集", trimmed)
	if !w.info.IsAdmin {
		res.Detail += "（普通权限仅能整理当前用户进程）"
	}
	return res, nil
}

// ---- diagnostics ----

func (w *winSystem) Diagnostics() []DiagItem {
	powercfgOK := false
	if _, err := exec.LookPath("powercfg.exe"); err == nil {
		powercfgOK = true
	}
	var items []DiagItem
	items = append(items, DiagItem{Name: "内存 / CPU 采样", OK: true, Detail: "GlobalMemoryStatusEx + GetSystemTimes（无依赖、无需管理员）"})
	items = append(items, DiagItem{Name: "内存整理", OK: true, Detail: "EmptyWorkingSet 逐进程整理工作集" + adminSuffix(w.info.IsAdmin, "，管理员可整理全部进程", "，普通权限仅限当前用户进程")})
	items = append(items, DiagItem{Name: "磁盘垃圾清理", OK: true, Detail: "用户临时文件 / 回收站 / 浏览器缓存等直接清理；系统目录需管理员"})
	items = append(items, DiagItem{Name: "注册表优化备份", OK: true, Detail: "修改前自动备份原值到用户配置目录，关闭开关即还原"})
	items = append(items, DiagItem{Name: "电源计划 / 休眠", OK: powercfgOK, Detail: map[bool]string{true: "powercfg 可用", false: "未找到 powercfg.exe"}[powercfgOK]})
	items = append(items, DiagItem{Name: "进程管理", OK: true, Detail: "关键系统进程受保护；可结束当前用户进程，管理员可结束服务进程"})
	items = append(items, DiagItem{Name: "开机自启", OK: true, Detail: "HKCU/HKLM Run 注册表项 + 用户/公共启动文件夹"})
	items = append(items, DiagItem{Name: "系统托盘", OK: true, Detail: "NSGo 原生系统托盘（关闭窗口收进托盘常驻）"})
	return items
}

func adminSuffix(admin bool, yes, no string) string {
	if admin {
		return yes
	}
	return no
}

func (w *winSystem) Advice() string {
	if !w.info.IsAdmin {
		return "当前以普通用户权限运行：用户级清理与优化（临时文件、回收站、浏览器缓存、外观与鼠标设置、内存整理）可直接使用；系统级优化（Windows 更新缓存、休眠文件、长路径、传递优化、IIS/系统日志）需要以管理员身份运行后解锁。所有改动都会先备份原值，关闭开关即可还原。"
	}
	return "当前以管理员权限运行：系统级优化与清理全部可用。所有注册表改动都会先备份原值，可随时关闭开关还原；清理类操作不可恢复，请确认勾选范围后再执行。"
}
