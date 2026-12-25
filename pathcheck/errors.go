package pathcheck

import "errors"

var (
	errInvalidPathTooLong  = errors.New("path component too long")
	errInvalidPathEmpty    = errors.New("path component cannot be empty")
	errInvalidEncoding     = errors.New("path component is not valid UTF-8")
	errUnassignedCodePoint = errors.New("path component holds a code point unassigned in Unicode 9.0")
	errCombiningRun        = errors.New("path component holds more than 28 combining marks in a row")

	errForbiddenChars    = errors.New("forbidden characters in path component")
	errForbiddenKeywords = errors.New("forbidden keywords in path component")
	errNoEndingSpaceDot  = errors.New("component cannot end with a space or dot")
	errUNCWithoutShare   = errors.New("a UNC path names a server and a share")

	// ErrInvalidPath is the error of every path, component or socket path
	// refused.
	ErrInvalidPath = errors.New("invalid filesystem path")
)
