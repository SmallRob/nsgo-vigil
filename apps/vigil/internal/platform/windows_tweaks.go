//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ---- registry helpers ----

type regRef struct {
	root     registry.Key
	rootName string
	path     string
	name     string
}

func (r regRef) key() string { return r.rootName + "|" + r.path + "|" + r.name }

type regVal struct {
	Exists bool   `json:"exists"`
	Type   uint32 `json:"type"`
	Data   []byte `json:"data,omitempty"`
}

func regGetRaw(ref regRef) regVal {
	k, err := registry.OpenKey(ref.root, ref.path, registry.QUERY_VALUE)
	if err != nil {
		return regVal{}
	}
	defer k.Close()
	n, typ, err := k.GetValue(ref.name, nil)
	if err != nil {
		return regVal{}
	}
	if n == 0 {
		return regVal{Exists: true, Type: typ}
	}
	buf := make([]byte, n)
	got, typ, err := k.GetValue(ref.name, buf)
	if err != nil && !errors.Is(err, registry.ErrShortBuffer) {
		return regVal{}
	}
	if got > len(buf) {
		got = len(buf)
	}
	return regVal{Exists: true, Type: typ, Data: buf[:got]}
}

func regWriteRaw(ref regRef, v regVal) error {
	if !v.Exists {
		k, err := registry.OpenKey(ref.root, ref.path, registry.SET_VALUE)
		if err != nil {
			return nil
		}
		defer k.Close()
		_ = k.DeleteValue(ref.name)
		return nil
	}
	k, _, err := registry.CreateKey(ref.root, ref.path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	switch v.Type {
	case registry.SZ:
		return k.SetStringValue(ref.name, decodeUTF16(v.Data))
	case registry.EXPAND_SZ:
		return k.SetExpandStringValue(ref.name, decodeUTF16(v.Data))
	case registry.DWORD:
		if len(v.Data) >= 4 {
			val := uint32(v.Data[0]) | uint32(v.Data[1])<<8 | uint32(v.Data[2])<<16 | uint32(v.Data[3])<<24
			return k.SetDWordValue(ref.name, val)
		}
		return k.SetDWordValue(ref.name, 0)
	case registry.QWORD:
		if len(v.Data) >= 8 {
			var val uint64
			for i := 0; i < 8; i++ {
				val |= uint64(v.Data[i]) << (8 * uint(i))
			}
			return k.SetQWordValue(ref.name, val)
		}
		return k.SetQWordValue(ref.name, 0)
	default:
		return k.SetBinaryValue(ref.name, v.Data)
	}
}

func decodeUTF16(b []byte) string {
	n := len(b) / 2
	if n == 0 {
		return ""
	}
	u := make([]uint16, 0, n)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return windows.UTF16ToString(u)
}

func regDWORD(ref regRef) (uint32, bool) {
	k, err := registry.OpenKey(ref.root, ref.path, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(ref.name)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func regString(ref regRef) (string, bool) {
	k, err := registry.OpenKey(ref.root, ref.path, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(ref.name)
	if err != nil {
		return "", false
	}
	return v, true
}

func regSetDWORD(ref regRef, v uint32) error {
	k, _, err := registry.CreateKey(ref.root, ref.path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetDWordValue(ref.name, v)
}

func regSetString(ref regRef, v string) error {
	k, _, err := registry.CreateKey(ref.root, ref.path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(ref.name, v)
}

func broadcastSettingChange(area string) {
	p, err := windows.UTF16PtrFromString(area)
	if err != nil {
		return
	}
	var result uintptr
	procSendMessageTimeoutW.Call(0xffff, 0x001A, 0, uintptr(unsafe.Pointer(p)), 0x0002, 1500, uintptr(unsafe.Pointer(&result)))
}

// backupReg snapshots original registry values the first time a tweak is
// switched on, so switching it off restores exactly what was there.
func (w *winSystem) backupReg(id string, refs []regRef) {
	key := "backup." + id
	var existing map[string]regVal
	if w.store.Get(key, &existing) && existing != nil {
		return
	}
	bak := make(map[string]regVal, len(refs))
	for _, r := range refs {
		bak[r.key()] = regGetRaw(r)
	}
	w.store.Set(key, bak)
}

func (w *winSystem) restoreReg(id string) bool {
	key := "backup." + id
	var bak map[string]regVal
	if !w.store.Get(key, &bak) || bak == nil {
		return false
	}
	// We need the refs again to know root/path/name; stored key encodes them.
	for k, v := range bak {
		parts := strings.SplitN(k, "|", 3)
		if len(parts) != 3 {
			continue
		}
		ref := regRef{root: rootFromName(parts[0]), rootName: parts[0], path: parts[1], name: parts[2]}
		_ = regWriteRaw(ref, v)
	}
	w.store.Delete(key)
	return true
}

func rootFromName(n string) registry.Key {
	if n == "hklm" {
		return registry.LOCAL_MACHINE
	}
	return registry.CURRENT_USER
}

// ---- tweaks ----

var (
	hkcu = func(path, name string) regRef {
		return regRef{root: registry.CURRENT_USER, rootName: "hkcu", path: path, name: name}
	}
	hklm = func(path, name string) regRef {
		return regRef{root: registry.LOCAL_MACHINE, rootName: "hklm", path: path, name: name}
	}
)

const (
	highPerfGUID     = "8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c"
	powerSaverGUID   = "a1841308-3541-4fab-bc81-f71556f20b4a"
	balancedGUID     = "381b4222-f694-41f0-9685-ff5bb260df2e"
	ultimatePerfGUID = "e9a42b02-d5df-448d-aa00-03f14749eb61"
)

func (w *winSystem) keepAwakeRead() (bool, string) {
	w.kaMu.Lock()
	on := w.kaOn
	w.kaMu.Unlock()
	if on {
		return true, "演示模式已开启：屏幕与系统保持唤醒，不会自动息屏或休眠"
	}
	return false, "演示、投屏或长时间运行时阻止自动息屏与休眠（仅当前会话）"
}

func (w *winSystem) keepAwakeSet(on bool) error {
	w.kaMu.Lock()
	if on {
		if w.kaCancel == nil {
			cancel := make(chan struct{})
			w.kaCancel = cancel
			w.kaOn = true
			go w.keepAwakeLoop(cancel)
		}
	} else {
		if w.kaCancel != nil {
			close(w.kaCancel)
			w.kaCancel = nil
		}
		w.kaOn = false
		procSetThreadExecutionState.Call(uintptr(0x80000000))
	}
	w.kaMu.Unlock()
	w.store.Set("session.keepawake", on)
	return nil
}

func (w *winSystem) keepAwakeLoop(cancel chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const (
		esContinuous      = 0x80000000
		esSystemRequired  = 0x00000001
		esDisplayRequired = 0x00000002
	)
	set := func() {
		procSetThreadExecutionState.Call(uintptr(esContinuous | esSystemRequired | esDisplayRequired))
	}
	set()
	t := time.NewTicker(25 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-cancel:
			procSetThreadExecutionState.Call(uintptr(esContinuous))
			return
		case <-t.C:
			set()
		}
	}
}

var powerSchemeRe = regexp.MustCompile(`(?i)GUID:\s*([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

func activePowerScheme() (guid, name string, err error) {
	out, err := runCmd(6*time.Second, "powercfg", "/getactivescheme")
	if err != nil {
		return "", "", fmt.Errorf("powercfg /getactivescheme 失败：%v %s", err, out)
	}
	return parsePowerSchemeOutput(out)
}

// parsePowerSchemeOutput parses "powercfg /getactivescheme" output, which is
// localized and decoded by decodeOutput: "Power Scheme GUID: <guid> (<name>)"
// or "电源方案 GUID: <guid>  (高性能)".
func parsePowerSchemeOutput(out string) (guid, name string, err error) {
	m := powerSchemeRe.FindStringSubmatch(out)
	if m == nil {
		return "", "", fmt.Errorf("无法解析电源计划输出：%s", out)
	}
	guid = strings.ToLower(m[1])
	rest := out[len(m[0]):]
	if i := strings.IndexAny(rest, "("); i >= 0 {
		rest = rest[i+1:]
		if j := strings.LastIndexAny(rest, ")"); j > 0 {
			name = strings.TrimSpace(rest[:j])
		}
	}
	return guid, name, nil
}

func (w *winSystem) Tweaks() []Tweak {
	powercfgOK := false
	if _, err := exec.LookPath("powercfg.exe"); err == nil {
		powercfgOK = true
	}

	transp := hkcu(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, "EnableTransparency")
	vfx := hkcu(`Software\Microsoft\Windows\CurrentVersion\Explorer\VisualEffects`, "VisualFXSetting")
	minAnimate := hkcu(`Control Panel\Desktop\WindowMetrics`, "MinAnimate")
	mouseSpeed := hkcu(`Control Panel\Mouse`, "MouseSpeed")
	mouse1 := hkcu(`Control Panel\Mouse`, "MouseThreshold1")
	mouse2 := hkcu(`Control Panel\Mouse`, "MouseThreshold2")
	hideExt := hkcu(`Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`, "HideFileExt")
	menuDelay := hkcu(`Control Panel\Desktop`, "MenuShowDelay")
	longPaths := hklm(`SYSTEM\CurrentControlSet\Control\FileSystem`, "LongPathsEnabled")
	doMode := hklm(`SOFTWARE\Microsoft\Windows\CurrentVersion\DeliveryOptimization\Config`, "DODownloadMode")
	hib := hklm(`SYSTEM\CurrentControlSet\Control\Power`, "HibernateEnabled")

	tweaks := []Tweak{
		{
			ID: "keepawake", Title: "演示模式：阻止息屏与休眠",
			Desc: "演示、投屏、长时间下载或跑任务时保持屏幕常亮、系统不休眠", Category: "性能与电源",
			Scope: "仅当前会话", Session: true, Available: true,
			Read: w.keepAwakeRead,
			Set:  w.keepAwakeSet,
		},
		{
			ID: "visual", Title: "关闭透明效果与窗口动画",
			Desc: "把性能选项调为「调整为最佳性能」，关闭透明、淡入淡出与窗口动画，界面响应更快", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				t, tok := regDWORD(transp)
				v, vok := regDWORD(vfx)
				m, mok := regString(minAnimate)
				on := tok && t == 0 && vok && v == 2 && mok && m == "0"
				if on {
					return true, "已关闭透明、窗口动画，性能选项为最佳性能"
				}
				return false, "将关闭透明效果与窗口动画（修改前自动备份原值）"
			},
			Set: func(on bool) error {
				refs := []regRef{transp, vfx, minAnimate}
				if on {
					w.backupReg("visual", refs)
					if err := regSetDWORD(transp, 0); err != nil {
						return err
					}
					if err := regSetDWORD(vfx, 2); err != nil {
						return err
					}
					if err := regSetString(minAnimate, "0"); err != nil {
						return err
					}
				} else if !w.restoreReg("visual") {
					_ = regSetDWORD(transp, 1)
					_ = regSetDWORD(vfx, 0)
					_ = regSetString(minAnimate, "1")
				}
				broadcastSettingChange("ImmersiveColorSet")
				broadcastSettingChange("WindowMetrics")
				return nil
			},
		},
		{
			ID: "extensions", Title: "显示文件扩展名",
			Desc: "资源管理器始终显示 .exe / .pdf / .docx 等扩展名，避免误开同名文件", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				v, ok := regDWORD(hideExt)
				if ok && v == 0 {
					return true, "资源管理器已显示文件扩展名"
				}
				return false, "将让资源管理器显示已知文件的扩展名"
			},
			Set: func(on bool) error {
				w.backupReg("extensions", []regRef{hideExt})
				val := uint32(1)
				if on {
					val = 0
				}
				if err := regSetDWORD(hideExt, val); err != nil {
					return err
				}
				broadcastSettingChange("AssociationChanged")
				return nil
			},
		},
		{
			ID: "menuDelay", Title: "加快菜单弹出速度",
			Desc: "把资源管理器/系统菜单的弹出延迟从 400ms 调到 0ms，操作更跟手", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				v, ok := regString(menuDelay)
				if ok && (v == "0" || v == "20") {
					return true, "菜单延迟已设为 " + v + " 毫秒（默认 400）"
				}
				return false, "将把菜单延迟从 400 毫秒调为 0 毫秒"
			},
			Set: func(on bool) error {
				w.backupReg("menuDelay", []regRef{menuDelay})
				val := "400"
				if on {
					val = "0"
				}
				if err := regSetString(menuDelay, val); err != nil {
					return err
				}
				broadcastSettingChange("WindowMetrics")
				return nil
			},
		},
		{
			ID: "mouseAccel", Title: "关闭鼠标指针加速",
			Desc: "去掉「提高指针精确度」加速曲线，鼠标移动与点击更可预测", Category: "显示与交互",
			Scope: "持久生效", Available: true,
			Read: func() (bool, string) {
				a, aok := regString(mouseSpeed)
				b, bok := regString(mouse1)
				c, cok := regString(mouse2)
				if aok && bok && cok && a == "0" && b == "0" && c == "0" {
					return true, "鼠标指针加速已关闭（原始移动，更精准）"
				}
				return false, "将关闭鼠标指针加速（修改前自动备份原值）"
			},
			Set: func(on bool) error {
				refs := []regRef{mouseSpeed, mouse1, mouse2}
				if on {
					w.backupReg("mouseAccel", refs)
					_ = regSetString(mouseSpeed, "0")
					_ = regSetString(mouse1, "0")
					_ = regSetString(mouse2, "0")
					applyMouseParams(0)
				} else if !w.restoreReg("mouseAccel") {
					_ = regSetString(mouseSpeed, "1")
					_ = regSetString(mouse1, "6")
					_ = regSetString(mouse2, "10")
					applyMouseParams(1)
				} else {
					v, _ := regString(mouseSpeed)
					if v == "0" {
						applyMouseParams(0)
					} else {
						applyMouseParams(1)
					}
				}
				return nil
			},
		},
		{
			ID: "highPower", Title: "切换到高性能电源计划",
			Desc: "解除处理器降频与节能限制，适合长时间编译、构建与压测（关闭恢复原计划）", Category: "性能与电源",
			Scope: "持久生效", NeedsAdmin: true, Available: powercfgOK,
			Unavail: "未找到 powercfg.exe，无法管理电源计划",
			Read: func() (bool, string) {
				guid, name, err := activePowerScheme()
				if err != nil {
					return false, "无法读取当前电源计划"
				}
				if guid == highPerfGUID || guid == ultimatePerfGUID {
					return true, "当前电源计划：" + name
				}
				return false, "当前电源计划：" + name + "；开启后切换到高性能"
			},
			Set: func(on bool) error {
				if on {
					if guid, _, err := activePowerScheme(); err == nil {
						w.store.Set("tweak.highPower.prev", guid)
					}
					_, err := runCmd(10*time.Second, "powercfg", "/setactive", highPerfGUID)
					if err == nil {
						return nil
					}
					// Hidden scheme: duplicate it first.
					out, derr := runCmd(10*time.Second, "powercfg", "-duplicatescheme", highPerfGUID)
					if derr != nil {
						return fmt.Errorf("切换高性能电源计划失败：%v %s", err, out)
					}
					newGUID := extractGUID(out)
					if newGUID == "" {
						return fmt.Errorf("切换高性能电源计划失败：%s", out)
					}
					if _, err2 := runCmd(10*time.Second, "powercfg", "/setactive", newGUID); err2 != nil {
						return fmt.Errorf("切换高性能电源计划失败：%v", err2)
					}
					return nil
				}
				target := balancedGUID
				var prev string
				if w.store.Get("tweak.highPower.prev", &prev) && prev != "" && prev != highPerfGUID && prev != ultimatePerfGUID {
					target = prev
				}
				if _, err := runCmd(10*time.Second, "powercfg", "/setactive", target); err != nil {
					return fmt.Errorf("还原电源计划失败：%v", err)
				}
				return nil
			},
		},
		{
			ID: "hibernate", Title: "禁用休眠并释放休眠文件",
			Desc: "关闭休眠会删除系统盘上的 hiberfil.sys（通常等于物理内存大小），可释放数 GB 空间", Category: "性能与电源",
			Scope: "持久生效", NeedsAdmin: true, Available: powercfgOK,
			Unavail: "未找到 powercfg.exe，无法管理休眠",
			Read: func() (bool, string) {
				v, ok := regDWORD(hib)
				if ok && v == 0 {
					return true, "休眠已关闭，hiberfil.sys 已移除"
				}
				return false, "休眠未关闭（hiberfil.sys 占用系统盘，约等于内存大小）"
			},
			Set: func(on bool) error {
				arg := "/h"
				state := "on"
				if on {
					state = "off"
				}
				if out, err := runCmd(15*time.Second, "powercfg", arg, state); err != nil {
					return fmt.Errorf("powercfg /h %s 失败：%v %s", state, err, out)
				}
				return nil
			},
		},
		{
			ID: "longPaths", Title: "启用长路径支持（>260 字符）",
			Desc: "允许 Win32 API 与资源管理器处理超过 260 个字符的路径，深层 node_modules 等不再报错", Category: "系统与网络",
			Scope: "持久生效", NeedsAdmin: true, Available: true,
			Read: func() (bool, string) {
				v, ok := regDWORD(longPaths)
				if ok && v == 1 {
					return true, "已允许超过 260 字符的长路径"
				}
				return false, "默认路径限制为 260 字符；开启后需注销/重启对部分程序生效"
			},
			Set: func(on bool) error {
				w.backupReg("longPaths", []regRef{longPaths})
				val := uint32(0)
				if on {
					val = 1
				}
				if err := regSetDWORD(longPaths, val); err != nil {
					return fmt.Errorf("写入长路径设置失败（需要管理员权限）：%w", err)
				}
				return nil
			},
		},
		{
			ID: "deliveryOpt", Title: "关闭传递优化 P2P 上传",
			Desc: "Windows 更新只从微软服务器下载，不再在局域网设备之间互相上传下载更新包", Category: "系统与网络",
			Scope: "持久生效", NeedsAdmin: true, Available: true,
			Read: func() (bool, string) {
				v, ok := regDWORD(doMode)
				if ok && v == 0 {
					return true, "传递优化已设为仅 HTTP，不再进行 P2P 传输"
				}
				return false, "传递优化可能正在后台占用上行带宽，开启后关闭 P2P"
			},
			Set: func(on bool) error {
				w.backupReg("deliveryOpt", []regRef{doMode})
				val := uint32(1)
				if on {
					val = 0
				}
				if err := regSetDWORD(doMode, val); err != nil {
					return fmt.Errorf("写入传递优化设置失败（需要管理员权限）：%w", err)
				}
				return nil
			},
		},
	}
	return tweaks
}

func applyMouseParams(speed int) {
	params := [3]int32{int32(speed), 0, 0}
	procSystemParametersInfoW.Call(0x0004 /*SPI_SETMOUSE*/, 0, uintptr(unsafe.Pointer(&params[0])), 3 /*UPDATEINIFILE|SENDCHANGE*/)
}

func extractGUID(s string) string {
	for _, f := range strings.Fields(s) {
		f = strings.Trim(f, "()[]{},.")
		f = strings.TrimPrefix(strings.ToLower(f), "guid:")
		if len(f) == 36 && strings.Count(f, "-") == 4 {
			return f
		}
	}
	return ""
}

// ---- autostart ----

type runKeyDef struct {
	scope      string
	root       registry.Key
	rootName   string
	path       string
	source     string
	needsAdmin bool
}

func (w *winSystem) runKeys() []runKeyDef {
	return []runKeyDef{
		{"hkcu", registry.CURRENT_USER, "hkcu", `Software\Microsoft\Windows\CurrentVersion\Run`, "当前用户 · 注册表 Run", false},
		{"hklm", registry.LOCAL_MACHINE, "hklm", `Software\Microsoft\Windows\CurrentVersion\Run`, "所有用户 · 注册表 Run", true},
		{"hklm32", registry.LOCAL_MACHINE, "hklm", `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`, "所有用户 · 注册表 Run (32 位)", true},
	}
}

func (w *winSystem) addDisabled(it AutoItem) {
	var idx []string
	_ = w.store.Get("autodisabled.index", &idx)
	found := false
	for _, x := range idx {
		if x == it.ID {
			found = true
		}
	}
	if !found {
		idx = append(idx, it.ID)
		w.store.Set("autodisabled.index", idx)
	}
	w.store.Set("autodisabled.item."+it.ID, it)
}

func (w *winSystem) removeDisabled(id string) {
	var idx []string
	_ = w.store.Get("autodisabled.index", &idx)
	out := idx[:0]
	for _, x := range idx {
		if x != id {
			out = append(out, x)
		}
	}
	w.store.Set("autodisabled.index", out)
	w.store.Delete("autodisabled.item." + id)
}

func (w *winSystem) listDisabled() []AutoItem {
	var idx []string
	_ = w.store.Get("autodisabled.index", &idx)
	var out []AutoItem
	for _, id := range idx {
		var it AutoItem
		if w.store.Get("autodisabled.item."+id, &it) {
			out = append(out, it)
		}
	}
	return out
}

func (w *winSystem) startupDirs() []struct {
	scope, dir, source string
	needsAdmin         bool
} {
	appdata := os.Getenv("APPDATA")
	pd := os.Getenv("ProgramData")
	var out []struct {
		scope, dir, source string
		needsAdmin         bool
	}
	if appdata != "" {
		out = append(out, struct {
			scope, dir, source string
			needsAdmin         bool
		}{"user", filepath.Join(appdata, `Microsoft\Windows\Start Menu\Programs\Startup`), "当前用户 · 启动文件夹", false})
	}
	if pd != "" {
		out = append(out, struct {
			scope, dir, source string
			needsAdmin         bool
		}{"common", filepath.Join(pd, `Microsoft\Windows\Start Menu\Programs\Startup`), "所有用户 · 启动文件夹", true})
	}
	return out
}

func (w *winSystem) Autostart() []AutoItem {
	var items []AutoItem
	// Registry Run keys.
	for _, rk := range w.runKeys() {
		k, err := registry.OpenKey(rk.root, rk.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		names, _ := k.ReadValueNames(-1)
		sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
		for _, n := range names {
			val, _, err := k.GetStringValue(n)
			if err != nil {
				continue
			}
			items = append(items, AutoItem{
				ID: "run:" + rk.scope + ":" + n, Name: n, Cmd: val,
				Source: rk.source, Location: rk.path, Enabled: true,
				NeedsAdmin: rk.needsAdmin, Kind: "run:" + rk.scope, Key: n,
			})
		}
		_ = k.Close()
	}
	// Disabled entries remembered by us.
	for _, it := range w.listDisabled() {
		if strings.HasPrefix(it.Kind, "run:") {
			it.Enabled = false
			items = append(items, it)
		}
	}
	// Startup folders.
	for _, sd := range w.startupDirs() {
		entries, err := os.ReadDir(sd.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			low := strings.ToLower(name)
			if low == "desktop.ini" {
				continue
			}
			disabled := strings.HasSuffix(low, ".vigildisabled")
			base := strings.TrimSuffix(name, ".vigildisabled")
			if e.IsDir() {
				continue
			}
			it := AutoItem{
				ID: "startup:" + sd.scope + ":" + base, Name: strings.TrimSuffix(base, filepath.Ext(base)),
				Cmd: filepath.Join(sd.dir, base), Source: sd.source, Location: sd.dir,
				Enabled: !disabled, NeedsAdmin: sd.needsAdmin, Kind: "startup:" + sd.scope, Key: filepath.Join(sd.dir, name),
			}
			if disabled {
				it.Note = "已由 Vigil禁用"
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

func (w *winSystem) SetAutostart(item AutoItem, enabled bool) error {
	if item.NeedsAdmin && !w.info.IsAdmin {
		return errors.New("该启动项属于系统级（所有用户），需要以管理员身份运行才能修改")
	}
	switch {
	case strings.HasPrefix(item.Kind, "run:"):
		scope := strings.TrimPrefix(item.Kind, "run:")
		var rk *runKeyDef
		for _, d := range w.runKeys() {
			if d.scope == scope {
				dd := d
				rk = &dd
				break
			}
		}
		if rk == nil {
			return errors.New("未知的注册表启动项位置")
		}
		k, _, err := registry.CreateKey(rk.root, rk.path, registry.SET_VALUE|registry.QUERY_VALUE)
		if err != nil {
			return fmt.Errorf("打开注册表启动项失败（需要管理员权限）：%w", err)
		}
		defer k.Close()
		if enabled {
			cmd := item.Cmd
			if cmd == "" {
				return errors.New("缺少原始启动命令，无法恢复")
			}
			if err := k.SetStringValue(item.Key, cmd); err != nil {
				return err
			}
			w.removeDisabled(item.ID)
			return nil
		}
		val, _, err := k.GetStringValue(item.Key)
		if err != nil {
			val = item.Cmd
		}
		it := item
		it.Enabled = false
		it.Cmd = val
		w.addDisabled(it)
		if err := k.DeleteValue(item.Key); err != nil {
			w.removeDisabled(it.ID)
			return err
		}
		return nil
	case strings.HasPrefix(item.Kind, "startup:"):
		path := item.Key
		if enabled {
			if strings.HasSuffix(strings.ToLower(path), ".vigildisabled") {
				target := path[:len(path)-len(".vigildisabled")]
				if err := os.Rename(path, target); err != nil {
					return err
				}
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(path), ".vigildisabled") {
			return nil
		}
		if _, err := os.Stat(path); err != nil {
			return errors.New("启动项文件已不存在")
		}
		return os.Rename(path, path+".vigildisabled")
	default:
		return errors.New("不支持的启动项类型")
	}
}
