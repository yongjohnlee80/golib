//go:build !windows

package local

import "os"

// openRootShared opens the directory at abs as a root. Unix lets a directory go whoever holds it.
func openRootShared(abs string) (*os.Root, error) { return os.OpenRoot(abs) }
