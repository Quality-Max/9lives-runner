package realpath

import (
	"strings"

	"golang.org/x/sys/windows"
)

// Resolve returns the location of an existing path after every link. The
// system reports where the opened file is, so symbolic links, junctions,
// substituted drives and short names all resolve to one form.
func Resolve(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, windows.MAX_PATH)
	for {
		// Zero flags ask for the normalized name with a drive letter.
		length, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil {
			return "", err
		}
		if int(length) < len(buffer) {
			break
		}
		buffer = make([]uint16, length+1)
	}
	resolved := windows.UTF16ToString(buffer)
	if share, ok := strings.CutPrefix(resolved, `\\?\UNC\`); ok {
		return `\\` + share, nil
	}
	return strings.TrimPrefix(resolved, `\\?\`), nil
}
