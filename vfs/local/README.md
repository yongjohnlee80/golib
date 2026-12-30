# vfs/local

The `vfs.FS` driver for a directory on local disk, on Linux, macOS and Windows. Each platform commits
relative to the parent directory it pinned: a directory fd on Unix (`golang.org/x/sys/unix`), a
directory handle on Windows (`golang.org/x/sys/windows`). Other platforms get no driver rather than a
weaker one.

```go
fsys, err := local.New("/srv/kb", local.WithLogger(log))
```

## How it stays inside the root

Every name is resolved through `os.Root`, so `..`, absolute names and symlinks that point outside the
root cannot reach outside it. Writes go further: the parent directory is opened once through the root
and **pinned by fd**, and the temp file is created, committed and cleaned up relative to that fd with
base names only. A concurrent rename of the directory, or a symlink swapped in on its path, cannot
split the temp file from its commit or move either outside the root.

## The root's lifetime

By default the root is opened once, by `New`, and held until `Close`: the directory stays the one
opened even if its path changes. With `local.RootPerOperation()` each operation opens the root and
closes it after, so nothing holds the directory between operations, and it can be removed or renamed
meanwhile: on Windows a directory an open handle holds can be neither. An operation keeps one root
for its whole length (a write's from its temp file to its commit), and every name still resolves
through it. A watch keeps only its own hold on the directory it watches, and checks that directory's
identity through a root of its own each time. Between operations the root is whatever directory is at
the path.

```go
fsys, err := local.New(dir, local.RootPerOperation()) // nothing held between operations
```

## Reads

`Open` opens only a regular file. A directory, a FIFO, a socket or a device is refused, and a FIFO
without waiting for a writer: the open is non-blocking, and the file it opened is the one checked
and streamed, so a name swapped for a FIFO after a caller looked at it cannot stall the read.

## Writes

1. condition check under a per-name lock (exact among callers of this `FS`);
2. `openat(O_CREAT|O_EXCL|O_NOFOLLOW)` a `.vfs-tmp-*` file in the pinned parent, copy, `fchmod`, `fsync`;
3. **commit** — one `renameat` (replace), or `renameat2(RENAME_NOREPLACE)` on Linux /
   `renameatx_np(RENAME_EXCL)` on macOS for `CreateExclusive` and `RenameNoReplace`;
4. `fsync` the parent. A failure from here on is a `*vfs.CommitError`.

On Windows, step 2 is an exclusive create through the `os.Root`, step 3 moves the entry by handle
(`NtSetInformationFile` with `FILE_RENAME_INFORMATION_EX`, relative to the destination's handle, with
`REPLACE_IF_EXISTS` only for a replace), and step 4 has nothing to flush (NTFS journals its metadata).

A filesystem that refuses the no-replace flag makes those calls return `errs.ErrUnsupported`. The
kernel's EINVAL is ambiguous (it also means "a directory moved into itself", e.g. through a symlink
alias), so on EINVAL a probe in the destination directory decides which it was.
Temp files are hidden from `ReadDir`, `Walk` and `Watch`, and are invalid names for callers.

Conditions are **not** exact against other processes: a write by another program that lands between
the check and the commit is overwritten. Watching can detect that on a best-effort basis, never
prevent it.

## Versions

`dev:inode:size:mtime-ns:ctime-ns` of the entry's `lstat` — O(1), no content hash. An atomic replace
changes the inode; an in-place edit moves mtime and ctime, and ctime cannot be set by user tools.
Limits: the filesystem's timestamp granularity, and inode reuse after delete + create. Hash content
yourself when you need content identity.

The version a write returns is of what that write left: it reads the entry back once and compares the
content. When another program has written the file by then, the version returned matches no entry, so
the next `WriteFileIf` with it is a conflict and overwrites nothing. The same goes for an entry that
could not be read back. One exception: a file this process may not read (a write-only mode) is judged
by its identity, size and modification time, or no save of it could be followed by another.

## Watching (Linux)

`Watch` uses inotify through x/sys — one instance per call, one watch per directory. Each watch
attaches to the directory the root resolved (opened through `os.Root`, watched via its
`/proc/self/fd` link), never to a re-traversed pathname.

- `vfs.Recursive()` watches subdirectories created or moved in later; each also yields an
  `OpOverflow` for its subtree, since what was inside before its watch landed is unknowable.
- A move inside the watch is `OpRemove(old)` + `OpCreate(new)`, and later events use the new path.
- A kernel queue overflow is an `OpOverflow`.
- **No silent gaps.** A subdirectory that cannot be watched at setup (permissions, `max_user_watches`,
  the descriptor limit) makes `Watch` return that error — fall back to `vfs.Poll`. One that appears
  later and cannot be watched ends the watch. So does the watched directory itself being deleted or
  moved: a final `OpOverflow{Path: ""}`, then the channel closes. A directory that vanished before its
  watch landed is not a gap; its parent reports it.
- Keep reading: a stalled consumer stalls the reader, and the kernel queue then overflows.
- `vfs.SkipDirs(pred)`: a skipped directory gets no watch, nor does anything under it — which also
  keeps `node_modules` from spending `max_user_watches`. Its own appearance is an `OpCreate`, never an
  `OpOverflow`.

## Watching (macOS)

Built with cgo, `Watch` uses one FSEvents stream per call (ADR golib-vfs-0002): file-level events,
a private serial dispatch queue, 50 ms coalescing. One stream covers the whole tree, so there is no
descriptor per directory and no ceiling on how many a root holds.

- The stream watches the directory's canonical path, taken with `F_GETPATH` from the directory the
  root opened (`/private/var`, not `/var`); events are mapped back to root-relative paths.
- FSEvents' flags accumulate per path, so presence is decided by an `lstat` when the event is
  handled: a vanished path is `OpRemove`, a present one `OpCreate` or `OpWrite`. A write to a recently
  created file may arrive as `OpCreate` (treat it like `OpWrite`, as everywhere).
- A directory that appears is `OpCreate` + `OpOverflow` for its subtree (a populated directory moved in
  reports only itself), except one `vfs.SkipDirs` names: `OpCreate` alone, and nothing inside it.
- FSEvents' own dropped-events report, or a consumer more than 16 384 records behind, is an
  `OpOverflow`; the watched directory deleted or moved is a final `OpOverflow{Path: ""}`, then the
  channel closes. A stream that cannot start makes `Watch` return the error.
- Not seen: changes another machine makes to a network volume.

A macOS build **without cgo** (`CGO_ENABLED=0`) has no `Watch`: `*local.FS` does not implement
`vfs.Watcher` there, and callers take `vfs.Poll`.

## Watching (Windows)

`Watch` uses one overlapped `ReadDirectoryChangesW` handle per call. One handle covers the whole
tree, so there is no ceiling on how many directories a root holds.

- The directory is opened through `os.Root`, and that handle is opened again relative to itself
  (`NtCreateFile` with an empty name, as `ReOpenFile` does) for listing and overlapped reads. No
  pathname is resolved after the root's, so a junction swapped in cannot move the watch outside.
- As on macOS, presence is decided by an `lstat` when a record is handled: a vanished name is
  `OpRemove`, a present one `OpCreate` (it appeared, or went and came back) or `OpWrite`.
- A directory that appears is `OpCreate` + `OpOverflow` for its subtree, except one `vfs.SkipDirs`
  names: `OpCreate` alone, and nothing inside it. The kernel still watches a skipped directory, so its
  changes count toward the buffer.
- The kernel keeps changes made between reads in a 64 KiB buffer; a consumer that falls behind until it
  overflows gets an `OpOverflow{Path: ""}`.
- The watched directory deleted, or moved or replaced, is a final `OpOverflow{Path: ""}`, then the
  channel closes. A moved directory reports nothing about itself, so it is noticed by a check made
  within a second of the last one, whether the watch is busy or idle.
