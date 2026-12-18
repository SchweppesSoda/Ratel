package native

import "testing"

func TestDesktopWriterImages(t *testing.T) {
	for _, name := range []string{
		"codex.exe", "chatgpt.exe", "cindy.exe", "cindyglobal.exe", "cindydev.exe", "xdt-maker.exe",
		"t3 code.exe", "t3 code (nightly).exe", "paseo.exe", "orca-desktop.exe", "orcad.exe", "herdr-dev.exe",
	} {
		if !desktopWriter(81, name, 80) || !desktopWriter(81, name, 0) {
			t.Errorf("missed active image %s", name)
		}
	}
	if desktopWriter(80, "codex.exe", 80) || !desktopWriter(80, "cindy.exe", 80) {
		t.Fatal("owned process exception escaped the provider")
	}
	for _, name := range []string{"node.exe", "notcodex.exe", "paseo-notes.exe", "electron.exe"} {
		if desktopWriter(12, name, 0) {
			t.Errorf("attributed generic or unrelated executable %s", name)
		}
	}
}
