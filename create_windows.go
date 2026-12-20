//go:build windows

//nolint:wrapcheck // createNew returns xos's error as os gives it, and makes one like it of the others
package filesystem

import (
	"os"
	"unsafe"

	"go.farcloser.world/xos"
	"golang.org/x/sys/windows"
)

const (
	// groupAndOthers is what a mode gives whoever is not the owner.
	groupAndOthers os.FileMode = 0o077
	// ownerWrite is the one bit of a mode Windows keeps, as a file that is
	// read-only without it.
	ownerWrite os.FileMode = 0o200
)

// createNew creates the file at a path that names none, open to be read and
// written. A perm that gives group and others nothing makes it the current
// user's alone; any other makes the file xos makes, with the access its
// directory gives it.
func createNew(path string, perm os.FileMode) (*os.File, error) {
	if perm&groupAndOthers != 0 {
		return xos.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
	}

	file, err := createPrivate(path, perm)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}

	return file, nil
}

// createPrivate creates the file with its access list, in the one call: a
// list set on a file that exists already leaves whoever opened it in between
// with the access the directory gave, to content written later.
//
// The file is otherwise the one xos.OpenFile creates with O_EXCL: shared for
// reading, writing and deleting, and never the target of a link at the path.
func createPrivate(path string, perm os.FileMode) (*os.File, error) {
	pathp, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}

	descriptor, err := ofTheUserAlone()
	if err != nil {
		return nil, err
	}

	security := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	}

	var attributes uint32 = windows.FILE_ATTRIBUTE_NORMAL
	if perm&ownerWrite == 0 {
		attributes = windows.FILE_ATTRIBUTE_READONLY
	}

	handle, err := windows.CreateFile(
		pathp,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		&security,
		windows.CREATE_NEW,
		attributes|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, err
	}

	return os.NewFile(uintptr(handle), path), nil
}

// ofTheUserAlone is the security descriptor of a file nobody but the user
// that creates it may open: an access list that takes nothing from the
// directory (D:P), of one entry, which allows (A) that user every right a
// file has (FA). The owner is left to the system, as for any file.
//
// The user is the thread's, which is the process's but on a thread that
// impersonates another account: the file is then created as that account,
// and a list naming the process's would keep its own creator out.
func ofTheUserAlone() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentThreadEffectiveToken().GetTokenUser()
	if err != nil {
		return nil, err
	}

	return windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
}
