//go:build linux || darwin || windows

package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/yongjohnlee80/golib/errs"
	"github.com/yongjohnlee80/golib/vfs"
)

// testHook, when set by this package's tests, is called at "precommit" and "postcommit" (a write),
// "readback" (a write, as it opens what it left), "prerename" (a rename, its check made, before it pins
// its parents) and "preremove" (a conditional removal, its check made, before the removal); a non-nil
// return is treated as a failure at that point. Production code never sets it.
var testHook func(point string) error

func hook(point string) error {
	if testHook == nil {
		return nil
	}
	return testHook(point)
}

func tempName(base string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return vfs.TempPrefix + base + "-" + hex.EncodeToString(b[:])
}

// cond is the condition a write commits under: none, the entry's version, or its absence.
type cond struct {
	ifVersion bool
	want      vfs.Version
	exclusive bool
}

// WriteFile replaces the file at name with r's content, atomically. The temporary file is created
// through the parent directory's pinned fd and committed with one rename on that same fd; see the
// package documentation for the error contract around the commit point.
func (f *FS) WriteFile(ctx context.Context, name string, r io.Reader, opts ...vfs.WriteOption) (vfs.FileInfo, error) {
	return f.write(ctx, name, r, cond{}, opts)
}

// WriteFileIf is WriteFile that commits only if the entry's current version is want.
func (f *FS) WriteFileIf(ctx context.Context, name string, r io.Reader, want vfs.Version, opts ...vfs.WriteOption) (vfs.FileInfo, error) {
	return f.write(ctx, name, r, cond{ifVersion: true, want: want}, opts)
}

// CreateExclusive writes name only if nothing exists there. The commit is one no-replace rename, so
// the file appears whole or not at all, even against other processes.
func (f *FS) CreateExclusive(ctx context.Context, name string, r io.Reader, opts ...vfs.WriteOption) (vfs.FileInfo, error) {
	return f.write(ctx, name, r, cond{exclusive: true}, opts)
}

func (f *FS) write(ctx context.Context, name string, r io.Reader, c cond, opts []vfs.WriteOption) (vfs.FileInfo, error) {
	cfg := vfs.ResolveWrite(opts)
	if err := f.enter(ctx, "write", name, true); err != nil {
		return vfs.FileInfo{}, err
	}
	defer f.leave()
	unlock := f.locks.lock(name)
	defer unlock()
	// one root for the whole write: its condition, its pinned parent, its commit and its readback
	root, release, err := f.useRoot()
	if err != nil {
		return vfs.FileInfo{}, err
	}
	defer release()

	// the condition, against the entry as it is now
	var cur os.FileInfo
	if fi, err := f.lstat(root, name); err == nil {
		cur = fi
	} else if !os.IsNotExist(err) {
		return vfs.FileInfo{}, err
	}
	if cur != nil {
		switch {
		case c.exclusive:
			return vfs.FileInfo{}, &vfs.ConflictError{Path: name, Current: info(name, cur)}
		case cur.Mode()&fs.ModeSymlink != 0:
			return vfs.FileInfo{}, &fs.PathError{Op: "write", Path: name, Err: errIsSymlink}
		case cur.IsDir():
			return vfs.FileInfo{}, &fs.PathError{Op: "write", Path: name, Err: errIsDir}
		case c.ifVersion && info(name, cur).Version != c.want:
			return vfs.FileInfo{}, &vfs.ConflictError{Path: name, Want: c.want, Current: info(name, cur)}
		}
	} else if c.ifVersion {
		return vfs.FileInfo{}, &vfs.ConflictError{Path: name, Want: c.want}
	}

	perm := fs.FileMode(0o644)
	switch {
	case cur != nil:
		perm = cur.Mode().Perm()
	case cfg.Perm != 0:
		perm = cfg.Perm
	}

	dir, base := vfs.Split(name)
	p, err := f.pin(root, dir)
	if err != nil {
		return vfs.FileInfo{}, err
	}
	defer p.close()

	tmp := tempName(base)
	t, err := p.createTemp(tmp, perm)
	if err != nil {
		return vfs.FileInfo{}, &fs.PathError{Op: "write", Path: name, Err: err}
	}
	committed := false
	defer func() {
		if !committed {
			_ = p.unlink(tmp)
		}
	}()
	w, err := fill(ctx, t, r, perm)
	if err != nil {
		return vfs.FileInfo{}, &fs.PathError{Op: "write", Path: name, Err: err}
	}
	if err := hook("precommit"); err != nil {
		return vfs.FileInfo{}, &fs.PathError{Op: "write", Path: name, Err: err}
	}

	// COMMIT POINT — one rename on the pinned parent fd
	if c.exclusive {
		err = p.renameNoReplace(tmp, p, base)
	} else {
		err = p.rename(tmp, p, base)
	}
	if err != nil {
		return vfs.FileInfo{}, f.commitFailed(root, "write", name, err, c.exclusive, p)
	}
	committed = true

	if err := f.afterCommit(name, p); err != nil {
		return vfs.FileInfo{}, err
	}
	out, err := f.readback(root, name, w)
	if err != nil {
		return vfs.FileInfo{}, &vfs.CommitError{Path: name, Err: err}
	}
	return out, nil
}

// written is what a write put in its temporary file: the file's own stat, before the commit, and its
// content's sum.
type written struct {
	fi  os.FileInfo
	sum uint64
}

var sumSeed = maphash.MakeSeed()

// fill copies r into t, fixes the mode (the umask applies at create), syncs and closes t.
func fill(ctx context.Context, t *os.File, r io.Reader, perm fs.FileMode) (written, error) {
	var w written
	var sum maphash.Hash
	sum.SetSeed(sumSeed)
	_, err := io.Copy(io.MultiWriter(t, &sum), ctxReader{ctx, r})
	if err == nil {
		err = t.Chmod(perm)
	}
	if err == nil {
		err = t.Sync()
	}
	if err == nil {
		w.sum = sum.Sum64()
		w.fi, err = fileStat(t)
	}
	if cerr := t.Close(); err == nil {
		err = cerr
	}
	return w, err
}

// foreign begins the version a write answers when the entry is no longer what it wrote. versionOf
// makes none like it, so it matches no entry.
const foreign = "other:"

// readback is what a write left at name. Another process may have written there between the commit
// and this look: the entry is then its, and its version answered as this write's would have the
// caller's next conditional write overwrite it without a conflict. No stat tells the two apart, since
// the commit moves the ctime itself and a writer may keep the size and set the time back. So the
// content decides, read from the entry that was found; one that is not this write's is answered as the
// file this write committed, under a version that matches nothing.
func (f *FS) readback(root *os.Root, name string, w written) (vfs.FileInfo, error) {
	fi, err := f.lstat(root, name)
	if err != nil {
		return vfs.FileInfo{}, err
	}
	if fi.Mode().IsRegular() && fi.Size() == w.fi.Size() && f.holds(root, name, fi, w) {
		return info(name, fi), nil // a write since this look has moved the entry on from fi's version
	}
	out := info(name, w.fi)
	out.Version = foreign + out.Version
	return out, nil
}

// holds reports whether the file at name, found as fi, reads whole as what w wrote. A file this
// process may not read (its mode gives its owner no read) is taken as w's when it is the same file
// with the same time: refused, no save of it could ever be followed by another. Any other failure to
// open it says nothing of the content, and the file is not taken as w's.
func (f *FS) holds(root *os.Root, name string, fi os.FileInfo, w written) bool {
	var file *os.File
	err := hook("readback")
	if err == nil {
		file, err = root.OpenFile(name, readFlags, 0)
	}
	if errors.Is(err, fs.ErrPermission) {
		return sameFile(w.fi, fi) && fi.ModTime().Equal(w.fi.ModTime())
	}
	if err != nil {
		return false
	}
	defer file.Close()
	if st, err := fileStat(file); err != nil || !st.Mode().IsRegular() || versionOf(st) != versionOf(fi) {
		return false // not the entry that was found
	}
	var got maphash.Hash
	got.SetSeed(sumSeed)
	_, err = io.Copy(&got, io.LimitReader(file, fi.Size()+1)) // one that grows is not read on and on
	return err == nil && got.Sum64() == w.sum
}

// commitFailed maps a failed commit rename. Only a no-replace commit gives EEXIST and the flag errnos
// their meaning — an existing target is a conflict, a filesystem without the flag is unsupported. An
// EINVAL is unsupported only when a probe in dst shows the flag is refused there; otherwise it is the
// kernel's path error (a directory moved into itself through a symlink alias). A plain rename's errors
// are returned as they are.
func (f *FS) commitFailed(root *os.Root, op, name string, err error, noReplace bool, dst *parent) error {
	switch {
	case noReplace && isExist(err):
		cur := vfs.FileInfo{}
		if fi, serr := f.lstat(root, name); serr == nil {
			cur = info(name, fi)
		}
		return &vfs.ConflictError{Path: name, Current: cur}
	case noReplace && (isNoReplaceUnsupported(err) || isRenameInvalid(err) && !dst.supportsNoReplace()):
		return &fs.PathError{Op: op, Path: name, Err: errs.WrapCause(errs.ErrUnsupported, err,
			"the filesystem under %s has no atomic no-replace rename", name)}
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

// afterCommit runs the steps after the commit point; every failure is a *vfs.CommitError.
func (f *FS) afterCommit(name string, parents ...*parent) error {
	if err := hook("postcommit"); err != nil {
		return &vfs.CommitError{Path: name, Err: err}
	}
	for _, p := range parents {
		if err := p.sync(); err != nil {
			return &vfs.CommitError{Path: name, Err: err}
		}
	}
	return nil
}

// Rename moves from to to — a file, symlink or directory — with one rename on the two pinned parent
// fds, replacing an existing file at to.
func (f *FS) Rename(ctx context.Context, from, to string) error {
	return f.rename(ctx, from, to, false)
}

// RenameNoReplace is Rename that refuses to replace an existing entry at to.
func (f *FS) RenameNoReplace(ctx context.Context, from, to string) error {
	return f.rename(ctx, from, to, true)
}

func (f *FS) rename(ctx context.Context, from, to string, noReplace bool) error {
	if err := vfs.CheckMutable("rename", from); err != nil {
		return err
	}
	if err := f.enter(ctx, "rename", to, true); err != nil {
		return err
	}
	defer f.leave()
	// Refused here for a clear error. A move into itself through a symlink alias still reaches the
	// kernel; commitFailed tells its EINVAL from an unsupported flag with a probe.
	if strings.HasPrefix(to, from+"/") {
		return &fs.PathError{Op: "rename", Path: to,
			Err: errs.Wrap(errs.ErrInvalidArgument, "cannot move %q into itself", from)}
	}
	unlock := f.locks.lock(from, to)
	defer unlock()
	// one root for the whole rename: its check, both pinned parents, its commit and its readback
	root, release, err := f.useRoot()
	if err != nil {
		return err
	}
	defer release()

	if _, err := f.lstat(root, from); err != nil {
		return err
	}
	if err := hook("prerename"); err != nil {
		return &fs.PathError{Op: "rename", Path: to, Err: err}
	}
	fromDir, fromBase := vfs.Split(from)
	toDir, toBase := vfs.Split(to)
	src, err := f.pin(root, fromDir)
	if err != nil {
		return err
	}
	defer src.close()
	dst := src
	if toDir != fromDir {
		if dst, err = f.pin(root, toDir); err != nil {
			return err
		}
		defer dst.close()
	}
	if noReplace {
		err = src.renameNoReplace(fromBase, dst, toBase)
	} else {
		err = src.rename(fromBase, dst, toBase)
	}
	if err != nil {
		return f.commitFailed(root, "rename", to, err, noReplace, dst)
	}
	parents := []*parent{src}
	if dst != src {
		parents = append(parents, dst)
	}
	if err := f.afterCommit(to, parents...); err != nil {
		return err
	}
	if _, err := f.lstat(root, to); err != nil {
		return &vfs.CommitError{Path: to, Err: err}
	}
	return nil
}

// ctxReader aborts a copy once ctx ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
