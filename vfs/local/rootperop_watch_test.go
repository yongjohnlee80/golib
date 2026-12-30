//go:build linux || (darwin && cgo) || windows

package local

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/yongjohnlee80/golib/vfs"
)

// A watch under RootPerOperation keeps only its own hold on the directory it watches (its handle,
// or its inotify or FSEvents watch), nothing on the root, the watched directory's parent: on Linux
// no descriptor names the parent while the watch runs; the watched directory removed ends the watch;
// then the parent renames and goes, on every OS (Windows refuses either while a root holds it).
// While the watch runs, Windows refuses to rename the parent all the same: no directory with an
// open handle beneath it can be renamed there, so that is not asked (the mutant: the root held).
func TestAWatchUnderRootPerOperationLeavesItsRootFree(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "parent")
	if err := os.MkdirAll(filepath.Join(parent, "w"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := newPerOp(t, parent)
	events, _ := startWatch(t, f, "w")
	mustWrite(t, f, "w/a.md", "1")
	await(t, events, "w/a.md", vfs.OpCreate)
	if held := descriptorsUnder(t, parent); len(held) != 0 {
		t.Fatalf("while the watch runs the process holds %v", held)
	}
	if err := os.RemoveAll(filepath.Join(parent, "w")); err != nil {
		t.Fatalf("the watched directory can't be removed while the watch runs: %v", err)
	}
	seen := drainClosed(t, events)
	if len(seen) == 0 || seen[len(seen)-1] != (vfs.Event{Path: "", Op: vfs.OpOverflow}) {
		t.Fatalf("last event = %v, want OpOverflow{\"\"}", seen)
	}
	moved := parent + "-moved"
	if err := os.Rename(parent, moved); err != nil {
		t.Fatalf("the watch ended, its root still can't be renamed: %v", err)
	}
	if err := os.RemoveAll(moved); err != nil {
		t.Fatalf("the watch ended, its root still can't be removed: %v", err)
	}
}

// The watched directory's own removal still ends a RootPerOperation watch as it ends any: a final
// OpOverflow{""}, then the close.
func TestARootPerOperationWatchsDirectoryGoneEndsIt(t *testing.T) {
	parent := t.TempDir()
	f := newPerOp(t, parent)
	if err := f.MkdirAll(bg, "w/sub"); err != nil {
		t.Fatal(err)
	}
	events, _ := startWatch(t, f, "w")
	if err := os.RemoveAll(filepath.Join(parent, "w")); err != nil {
		t.Fatal(err)
	}
	seen := drainClosed(t, events)
	if len(seen) == 0 || seen[len(seen)-1] != (vfs.Event{Path: "", Op: vfs.OpOverflow}) {
		t.Fatalf("last event = %v, want OpOverflow{\"\"}", seen)
	}
}

// The driver's root is let go of while a watch under it runs: a program that deletes it with all that is
// in it is not refused, though the watch looks at the root for each file that goes. The watched directory
// is the root itself, and one in it. The control is the same deletion with no watch.
func TestAWatchLetsItsRootBeDeleted(t *testing.T) {
	const rounds = 30
	for _, dir := range []string{".", "w"} {
		t.Run(dir, func(t *testing.T) {
			refused, control := []error(nil), 0
			for i := range rounds {
				full := func(name string) string {
					at := filepath.Join(t.TempDir(), name)
					in := filepath.Join(at, dir)
					if err := os.MkdirAll(in, 0o755); err != nil {
						t.Fatal(err)
					}
					for n := range 8 {
						if err := os.WriteFile(filepath.Join(in, fmt.Sprintf("%d.md", n)), nil, 0o644); err != nil {
							t.Fatal(err)
						}
					}
					return at
				}
				if err := os.RemoveAll(full("alone")); err != nil {
					control++
				}
				at := full(fmt.Sprintf("root%d", i))
				f := newPerOp(t, at)
				events, cancel := startWatch(t, f, dir)
				gone := make(chan struct{})
				go func() { // as a consumer does
					defer close(gone)
					for range events {
					}
				}()
				if err := os.RemoveAll(at); err != nil {
					refused = append(refused, err)
				}
				cancel()
				<-gone
			}
			if len(refused) > 0 {
				t.Errorf("of %d deletions %d were refused, and %d with no watch: %v", rounds, len(refused), control, refused[0])
			}
		})
	}
}
