//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWindowsProbe is a read-only probe of the live system. It is skipped
// unless VIGIL_PROBE=1, so regular test runs never depend on the host.
func TestWindowsProbe(t *testing.T) {
	if os.Getenv("VIGIL_PROBE") != "1" {
		t.Skip("set VIGIL_PROBE=1 to probe the live system (read-only)")
	}
	cfg := t.TempDir()
	sys := newWinSystem(cfg)
	info := sys.Info()
	t.Logf("info: %s | %s | kernel=%s | admin=%v | cores=%d | mem=%d | user=%s", info.Platform, info.OSName, info.Kernel, info.IsAdmin, info.Cores, info.MemTotal, info.User)
	t.Logf("mem: %+v", sys.Mem())
	sys.CPU()
	time.Sleep(200 * time.Millisecond)
	t.Logf("cpu: %.1f%%", sys.CPU())
	for _, v := range sys.Volumes() {
		t.Logf("vol: %s (%s %s) total=%d free=%d", v.Mount, v.Label, v.FS, v.Total, v.Free)
	}
	defs := sys.junkDefs()
	for _, d := range defs {
		start := time.Now()
		var b int64
		var n int
		if d.scan != nil {
			b, n = d.scan()
		} else {
			b, n = ScanRoots(FilterExisting(d.roots))
		}
		t.Logf("junk %-10s %10.1f MB %6d files  %v  roots=%v", d.id, float64(b)/(1<<20), n, time.Since(start).Round(time.Millisecond), d.roots)
	}
	for _, tw := range sys.Tweaks() {
		on, detail := false, tw.Unavail
		if tw.Available && tw.Read != nil {
			on, detail = tw.Read()
		}
		t.Logf("tweak %-12s avail=%-5v on=%-5v admin=%-5v scope=%-10s detail=%s", tw.ID, tw.Available, on, tw.NeedsAdmin, tw.Scope, detail)
	}
	procs := sys.Processes([]string{"notepad.exe"})
	killable := 0
	for _, p := range procs {
		if p.Killable {
			killable++
		}
	}
	t.Logf("processes: %d total, %d killable", len(procs), killable)
	for i := 0; i < 3 && i < len(procs); i++ {
		t.Logf("  proc #%d: %s pid=%d mem=%.1fMB protected=%v reason=%s user=%s", i+1, procs[i].Name, procs[i].PID, float64(procs[i].Mem)/(1<<20), procs[i].Protected, procs[i].Reason, procs[i].User)
	}
	autos := sys.Autostart()
	t.Logf("autostart: %d items", len(autos))
	for _, a := range autos {
		t.Logf("  auto: %s enabled=%v admin=%v source=%s cmd=%.60s", a.Name, a.Enabled, a.NeedsAdmin, a.Source, a.Cmd)
	}
	for _, d := range sys.Diagnostics() {
		t.Logf("diag: ok=%-5v %s — %s", d.OK, d.Name, d.Detail)
	}
}

// TestWindowsTweakRoundTrip toggles a reversible tweak on the live machine
// and restores it. Skipped unless VIGIL_LIVE_TWEAK=1.
func TestWindowsTweakRoundTrip(t *testing.T) {
	if os.Getenv("VIGIL_LIVE_TWEAK") != "1" {
		t.Skip("set VIGIL_LIVE_TWEAK=1 to round-trip a reversible tweak on the live machine")
	}
	sys := newWinSystem(t.TempDir())
	ids := []string{"extensions", "mouseAccel", "menuDelay", "visual"}
	tweaks := map[string]Tweak{}
	for _, tw := range sys.Tweaks() {
		tweaks[tw.ID] = tw
	}
	for _, id := range ids {
		tw, ok := tweaks[id]
		if !ok || !tw.Available {
			t.Logf("%s: unavailable, skipped", id)
			continue
		}
		beforeOn, beforeDetail := tw.Read()
		t.Logf("%s before: on=%v detail=%s", id, beforeOn, beforeDetail)
		if !beforeOn {
			if err := tw.Set(true); err != nil {
				t.Fatalf("%s enable: %v", id, err)
			}
			on, detail := tw.Read()
			if !on {
				t.Fatalf("%s did not turn on: %s", id, detail)
			}
			t.Logf("%s after enable: on=%v detail=%s", id, on, detail)
		}
		// restore to original state
		if err := tw.Set(beforeOn); err != nil {
			t.Fatalf("%s restore: %v", id, err)
		}
		afterOn, afterDetail := tw.Read()
		t.Logf("%s after restore: on=%v detail=%s", id, afterOn, afterDetail)
		if afterOn != beforeOn {
			t.Fatalf("%s did not restore to %v", id, beforeOn)
		}
	}
}

// TestWindowsCleanTempLive validates the real cleanup engine on the live
// machine: a sandbox fixture (including a link that must be skipped), the
// system temp folder, and the user's temp folder while skipping protected
// directory names. Skipped unless VIGIL_LIVE_CLEAN=1.
func TestWindowsCleanTempLive(t *testing.T) {
	if os.Getenv("VIGIL_LIVE_CLEAN") != "1" {
		t.Skip("set VIGIL_LIVE_CLEAN=1 to run the live cleanup test")
	}
	sys := newWinSystem(t.TempDir())

	// 1) sandbox fixture: old file removed, fresh file kept, symlink skipped.
	sb := t.TempDir()
	oldFile := filepath.Join(sb, "old.tmp")
	freshFile := filepath.Join(sb, "fresh.tmp")
	oldDir := filepath.Join(sb, "olddir")
	if err := os.MkdirAll(filepath.Join(oldDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldData := make([]byte, 4096)
	if err := os.WriteFile(oldFile, oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "sub", "a.log"), oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshFile, oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(oldFile, past, past)
	_ = os.Chtimes(filepath.Join(oldDir, "sub", "a.log"), past, past)
	_ = os.Chtimes(filepath.Join(oldDir, "sub"), past, past)
	_ = os.Chtimes(oldDir, past, past)

	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(sb, "link.txt")
	linkCreated := os.Symlink(outside, link) == nil

	st := CleanPath(sb, CleanOpts{MinAge: 30 * time.Minute})
	t.Logf("fixture clean: freed=%d removed=%d errors=%v", st.Freed, st.Removed, st.Errors)
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("old file should be removed")
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("old dir should be removed")
	}
	if _, err := os.Stat(freshFile); err != nil {
		t.Fatalf("fresh file should be kept: %v", err)
	}
	if linkCreated {
		if _, err := os.Stat(outside); err != nil {
			t.Fatalf("symlink target must not be touched: %v", err)
		}
	}

	// 2) real temp roots (system temp + user temp without the sandbox dir).
	sysroot := os.Getenv("SystemRoot")
	local := os.Getenv("LOCALAPPDATA")
	roots := []string{filepath.Join(sysroot, "Temp"), filepath.Join(local, "Temp")}
	var total CleanStats
	for _, root := range roots {
		st := CleanPath(root, CleanOpts{MinAge: 30 * time.Minute, SkipNames: []string{"3", "vigil"}})
		t.Logf("live temp %s: freed=%.1f MB removed=%d errors=%d %v", root, float64(st.Freed)/(1<<20), st.Removed, len(st.Errors), st.Errors)
		total.Freed += st.Freed
		total.Removed += st.Removed
	}
	t.Logf("live temp total: freed=%.1f MB removed=%d", float64(total.Freed)/(1<<20), total.Removed)
	_ = sys
}

// TestWindowsTweaksRead prints every tweak's live read-back without scanning.
func TestWindowsTweaksRead(t *testing.T) {
	if os.Getenv("VIGIL_PROBE") != "1" {
		t.Skip("set VIGIL_PROBE=1 to read live tweak state")
	}
	sys := newWinSystem(t.TempDir())
	for _, tw := range sys.Tweaks() {
		on, detail := false, tw.Unavail
		if tw.Available && tw.Read != nil {
			on, detail = tw.Read()
		}
		t.Logf("%-12s avail=%-5v on=%-5v detail=%s", tw.ID, tw.Available, on, detail)
	}
}

// TestDecodeOutputGBK checks OEM code page (GBK) console output decodes cleanly.
func TestDecodeOutputGBK(t *testing.T) {
	got := decodeOutput([]byte{0xb8, 0xdf, 0xd0, 0xd4, 0xc4, 0xdc}) // GBK "高性能"
	if got != "高性能" {
		t.Fatalf("decodeOutput = %q, want 高性能", got)
	}
	if s := decodeOutput([]byte("High performance")); s != "High performance" {
		t.Fatalf("ASCII output changed: %q", s)
	}
}
