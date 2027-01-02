package gui

import (
	"os"
	"strings"
	"testing"
)

// verifiedGio is the Gio release the backend's input-method handling was verified against. It
// relies on Gio behaviour no API states:
//   - text input opens only for key.SoftKeyboardCmd, and closes on every focus change;
//   - a composition is cancelled when the snippet or selection the app reports differs from
//     the input method's, so key.SnippetEvent must be answered and key.SelectionEvent mirrored;
//   - committed text and keys reach the app in the order the input method sent them.
//
// A new Gio can change any of these silently. Before moving this constant, read Gio's diff of
// io/input/key.go and app/{ime,window,os_wayland,os_macos}.go, then type Korean with a Hangul
// input method on Wayland and on macOS: every composing stage stays visible, a syllable is
// never hidden under the next, and Enter after Hangul lands after the last syllable.
//
// Verified for the native-drop fork github.com/yongjohnlee80/gio by Johno, 2026-10-16: Hangul on
// macOS (AutoDoc f47adea, gio v0.1.1) and on Wayland, the L1–L9 matrix on Hyprland 0.56.2
// (AutoDoc 3764c71, gio v0.1.1). v0.1.3 differs from v0.1.1 only in the Wayland drop path
// (app/drop.go and os_wayland.go's drop handling), which no input-method path reaches. v0.1.4
// leaves io/input/key.go, app/ime.go and the macOS sources unchanged; in app/window.go and
// os_wayland.go it adds only PreferVulkan, ExternalCaps and the Vulkan-first context choice.
// v0.1.5 (2026-10-29) leaves io/input/key.go, app/ime.go, app/os_wayland.go and app/os_macos.go
// unchanged; in app/window.go it only moves the "sync/atomic" import into the standard group and
// moves CustomRenderer's doc comment back onto it. Its changes are the renderer's (gpu/, the
// Vulkan buffer pool and the content-keyed path cache) and text/'s path-cache budget. v0.1.6
// (2026-10-29) changes gpu/ only (the vertex scratch given back, frame ops cleared at reset): no
// input-method source, and nothing under app/ or io/. v0.1.8 (2027-01-02, read from v0.1.6, no Hangul
// typed) leaves io/, app/ime.go and the macOS sources unchanged. In app/window.go and os_wayland.go it
// adds the skipped frame, when the GPU has no image in time: its events and its editor state go to the
// input method as a presented frame's do (processFrame), only the picture waits for the next one. In
// app/os_windows.go it shows a window again that came up minimized unasked. v0.1.9 (2027-01-02, read
// from v0.1.8, no Hangul typed) changes six lines of app/window.go: an Invalidate that comes while a
// frame is drawn leads to another frame. That frame reports the editor's state as any other does.
// v0.1.10 (2027-01-02, read from v0.1.9, no Hangul typed) changes Wayland's loop in app/os_wayland.go: a
// wake that comes beside a clipboard read isn't lost, and the program's own close wakes the loop. What the
// input method sends, and the order it is handed on in, is as it was. Its golang.org/x/text is v0.44.0.
const verifiedGio = "v0.1.10"

// The module requires exactly the Gio release the input-method handling was verified against.
func TestGioIsTheVersionTheIMEContractWasVerifiedAgainst(t *testing.T) {
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(mod), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "github.com/yongjohnlee80/gio" || len(f) >= 3 && f[0] == "require" && f[1] == "github.com/yongjohnlee80/gio" {
			v := f[1]
			if f[0] == "require" {
				v = f[2]
			}
			if v != verifiedGio {
				t.Fatalf("go.mod requires Gio fork %s, but the input-method handling was verified against %s. "+
					"Re-verify it as verifiedGio's comment says, then move verifiedGio.", v, verifiedGio)
			}
			return
		}
	}
	t.Fatal("go.mod does not require the native-drop Gio fork")
}
