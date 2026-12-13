# filesystem

What a program needs on a filesystem and the standard library leaves to it, the
same on Linux, macOS and Windows.

## pathcheck

`pathcheck` says whether a path, or one name in it, is one a filesystem entry
can carry on Linux, macOS or Windows: the length, the reserved characters and
names, the encoding. Every platform's rules are available on every platform,
so a program on macOS can refuse a name Windows would not take.

```go
import "github.com/forkcloser/go-filesystem/pathcheck"

err := pathcheck.ValidateComponent(name)         // for the running platform
err = pathcheck.Windows().Validate(`C:\dir\nul`) // refused: a reserved name
```

It says nothing about where a path points: keeping a path under a directory is
`os.Root`'s job, or `filepath.IsLocal`'s.

## Developing

Every workflow runs through `just`: `just lint`, `just test`, `just fix`;
`just --list` shows the rest. The contributor rules are in `AGENTS.md`.
