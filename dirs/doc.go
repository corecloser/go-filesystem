// Package dirs says where an application keeps its files, by the convention
// of the platform it runs on: the XDG base directories on Linux and the other
// Unix systems, ~/Library on macOS, the profile's AppData on Windows.
//
// An [App] is made from the application's name, once, and gives each
// directory by its purpose: [App.Data], [App.State], [App.Config],
// [App.Cache], [App.Logs], [App.Runtime].
//
// dirs names a directory and touches nothing: the directory may not exist,
// and creating it, with the mode its content calls for, is the caller's.
// The XDG specification asks for 0700 where it speaks of one.
//
// [HomeDir] is the user's home directory itself. A process without one has
// no directory under it either, and each is then [ErrNoHome].
//
// No directory is a relative path, which names another directory wherever the
// process stands. An XDG variable or %LOCALAPPDATA% that holds one counts as
// absent. A relative home directory is no home directory, and a relative
// %APPDATA% or temporary directory is an error.
//
// Temporary files have no directory here: os.MkdirTemp and os.CreateTemp
// make an entry of the program's own, where a path built in the temporary
// directory every user shares is one another user can make first.
package dirs
