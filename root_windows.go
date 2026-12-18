package filesystem

import "os"

// openRoot opens no directory on Windows: a file goes by its path there.
// The limit met there is on a file's whole path, and the temporary file's
// is the longer whichever way it is made: an open directory is taken to
// gain nothing, which has not been tried. The longest paths the system
// takes for a file are still refused.
func openRoot(string, os.FileMode) *os.Root { return nil }
