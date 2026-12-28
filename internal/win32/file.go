//go:build windows

package win32

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// ReadFileShared opens path with FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE
// so files held open by running Chromium/ZFGameBrowser processes (such as webCaches data_2)
// can be read without sharing violations.
func ReadFileShared(path string) ([]byte, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("ReadFileShared %s: %w", path, err)
	}

	h, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("CreateFile shared read %s: %w", path, err)
	}

	f := os.NewFile(uintptr(h), path)
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read shared file %s: %w", path, err)
	}
	return data, nil
}
