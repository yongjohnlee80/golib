//go:build windows

package local

import (
	"os"
	"path/filepath"
)

// openRootShared opens the directory at abs as a root that another program may delete while it is open.
//
// os.OpenRoot opens it without FILE_SHARE_DELETE, and a watch opens its root for each change it looks
// at: a program that deletes the directory with what is in it was refused, for the root was open again
// as each file in it went. What is opened beneath a root is shared for deletion, so abs is opened from
// its volume's own directory, which no one deletes. The volume's may not be the user's to open, and a
// junction on the way leads out of it: then it is os.OpenRoot's.
func openRootShared(abs string) (*os.Root, error) {
	volume := filepath.VolumeName(abs) + string(filepath.Separator)
	if rel, err := filepath.Rel(volume, abs); err == nil && rel != "." {
		if v, err := os.OpenRoot(volume); err == nil {
			r, err := v.OpenRoot(rel)
			_ = v.Close()
			if err == nil {
				return r, nil
			}
		}
	}
	return os.OpenRoot(abs)
}
