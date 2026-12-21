# filesystem

What a program needs on a filesystem and the standard library leaves to it, the
same on Linux, macOS and Windows.

## WriteFile

`filesystem.WriteFile` is `os.WriteFile` made atomic: it writes a temporary
file beside the name, flushes it, and renames it over the name. A reader sees
the old content or the new, never part of one, and a write that fails before
the rename leaves the name as it was.

A write that returned survives a crash where the directory can be flushed
after the rename. It is not on Windows, nor in a directory the process may not
read, nor on a filesystem with no flush for a directory: there the data is
flushed and the rename is not, and a crash may bring the old content back.
When the flush of the directory fails, the write fails with the name already
holding the data.

```go
import "go.farcloser.world/filesystem"

err := filesystem.WriteFile(path, data, 0o600)
```

It replaces a file that readers hold open, on Windows too when they opened it
through [xos](https://github.com/corecloser/go-xos). The name holds a new file
after every write, so a symbolic link there is replaced, not written through.

A mode that gives group and others nothing, `0o600`, writes a file its owner
alone reads on every platform. Windows keeps no such mode, so there the file is
created with an access list that names the current user and nobody else and
takes nothing from its directory, the temporary file included, before it holds
any content. A service that runs as another account, the system's included,
does not read it; an administrator is kept out no more than root is by a mode.
Any other mode leaves the file the access its directory gives it.

### Content that comes as a stream

`filesystem.Create` starts the same write for content that is not held in
memory: it returns a `Pending`, an `io.Writer`, and `Commit` ends it as
`WriteFile` ends. Until then the name holds what it held.

```go
pending, err := filesystem.Create(path, 0o600)
if err != nil {
	return err
}

defer pending.Discard()

if _, err = io.Copy(pending, source); err != nil {
	return err
}

return pending.Commit()
```

- `Create` makes the temporary file at once, empty: that it returned shows
  that the directory takes a file there, before there is any content. The
  name itself is first tried by `Commit`.
- `Commit` refuses a name whose path no longer leads to the directory
  `Create` made the temporary file in: the content goes to the name or
  nowhere. It is a check before the rename, and no lock.
- `Discard` removes the temporary file, and does nothing after `Commit`:
  defer it.
- A process that ends before `Commit` leaves the name as it was, and the
  temporary file beside it, named `.tmp-` and the name and a number: nothing
  here removes it.
- A `Pending` gives no access to its file: content that needs a path, or to
  be written out of order, is written by the caller and published.

### A file of the caller's own

`filesystem.Publish` is the last step alone, for a file the caller made:
one that has a name readers know, or that is kept from one run to the next.
It flushes the file, renames it over the name, and flushes the directory.

```go
err := filesystem.Publish(partial, path)
```

- The file and the name are on one filesystem, in one directory or in two.
- It never removes the file: when it fails before the rename, both are as
  they were.
- The file is a regular file: a symbolic link, a directory or a FIFO is
  refused.
- It is opened to be flushed, for reading, and on Windows for writing: one
  the process may not open so is not published.
- It makes no file: the caller's keeps its mode, and on Windows the access it
  was made with.

## dirs

`dirs` says where an application keeps its files, by the platform's own
convention: the XDG base directories on Linux, `~/Library` on macOS, `AppData`
on Windows.

```go
import "go.farcloser.world/filesystem/dirs"

app, err := dirs.For("myapp")
// ...
data, err := app.Data()     // ~/.local/share/myapp, ~/Library/Application Support/myapp, ...
cache, err := app.Cache()   // also State, Config, Logs and Runtime
```

It names a directory and creates none: making it, with the mode its content
calls for, is the caller's.

`dirs.HomeDir` is the user's home directory. A process without one, as a
service account's or a bare container's, gets `dirs.ErrNoHome`, from it and
from every directory that is under the home directory.

No directory is a relative path. An XDG variable or `%LOCALAPPDATA%` that
holds one counts as absent; a relative home directory is no home directory,
and a relative `%APPDATA%` or temporary directory is an error.

## flock

`flock` locks a lock file between processes, exclusively or shared, with one
contract on Linux, macOS and Windows.

```go
import "go.farcloser.world/filesystem/flock"

lock, err := flock.Exclusive(ctx, path) // waits; TryExclusive does not
// ...
err = lock.Unlock()
```

A call that waits takes a context, and waits no longer than it: one that ends
first is `flock.ErrLockWouldBlock` and the context's error. The context bounds
the wait and nothing else, so a lock that is free is granted whatever the
context says, and a lock granted is held until its `Unlock`.

Neither platform's own wait can be told to stop, so only a context that cannot
end, as `context.Background()`, waits there. Under any other the call asks
again every few milliseconds: it has the lock some milliseconds after it is
freed, and holders that release it and take it again between two asks can keep
it waiting.

A lock file is a file the caller makes, and it is the lock and nothing else:
`flock` creates no file and removes none, and a path that holds no regular file
fails the same way on every platform.

## iox

`iox.ReadSeeker` is a buffered `io.ReadSeeker`, which `bufio` does not have.
It serves small reads from its buffer and keeps the buffer across a small
forward seek, which is how a decoder walks a file.

```go
import "go.farcloser.world/filesystem/iox"

file, err := os.Open(path)
// ...
stream := iox.NewReadSeeker(file)
defer stream.Close() // closes the file
```

## pathcheck

`pathcheck` says whether a path, or one name in it, is one a filesystem entry
can carry on Linux, macOS or Windows: the length, the reserved characters and
names, the encoding. Every platform's rules are available on every platform,
so a program on macOS can refuse a name Windows would not take.

```go
import "go.farcloser.world/filesystem/pathcheck"

err := pathcheck.ValidateComponent(name)         // for the running platform
err = pathcheck.Windows().Validate(`C:\dir\nul`) // refused: a reserved name
```

It says nothing about where a path points: keeping a path under a directory is
`os.Root`'s job, or `filepath.IsLocal`'s.

## Developing

Every workflow runs through `just`: `just lint`, `just test`, `just fix`;
`just --list` shows the rest. The contributor rules are in `AGENTS.md`.
