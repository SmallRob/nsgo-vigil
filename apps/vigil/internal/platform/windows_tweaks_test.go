//go:build windows

package platform

import (
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestParsePowerSchemeOutput(t *testing.T) {
	// Chinese Windows writes powercfg output in GBK (OEM code page 936).
	enc, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("电源方案 GUID: 8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c  (高性能)"))
	if err != nil {
		t.Fatal(err)
	}
	out := decodeOutput(enc)
	if !utf8.ValidString(out) {
		t.Fatalf("decoded output is not valid UTF-8: %q", out)
	}
	guid, name, perr := parsePowerSchemeOutput(out)
	if perr != nil {
		t.Fatalf("parse failed: %v (%q)", perr, out)
	}
	if guid != "8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c" || name != "高性能" {
		t.Fatalf("got guid=%q name=%q", guid, name)
	}

	guid, name, perr = parsePowerSchemeOutput("Power Scheme GUID: 381b4222-f694-41f0-9685-ff5bb260df2e  (Balanced)")
	if perr != nil || guid != "381b4222-f694-41f0-9685-ff5bb260df2e" || name != "Balanced" {
		t.Fatalf("english: guid=%q name=%q err=%v", guid, name, perr)
	}
}
