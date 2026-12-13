// Package dirs says where an application keeps its files, by the convention
// of the platform it runs on: the XDG base directories on Linux and the other
// Unix systems, ~/Library on macOS, the profile's AppData on Windows.
//
// An [App] is made from the application's name, once, and gives each
// directory by its purpose: [App.Data], [App.State], [App.Config],
// [App.Cache], [App.Runtime].
//
// dirs names a directory and touches nothing: the directory may not exist,
// and creating it, with the mode its content calls for, is the caller's.
// The XDG specification asks for 0700 where it speaks of one.
//
// [HomeDir] is the user's home directory itself. A process without one has
// no directory under it either, and each is then [ErrNoHome].
package dirs
