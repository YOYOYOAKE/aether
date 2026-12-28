//go:build windows

package win32

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modDwmapi                 = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = modDwmapi.NewProc("DwmSetWindowAttribute")
)

const dwmwaUseImmersiveDarkMode = 20

// SetWindowDarkFrame toggles the Windows 10/11 immersive dark mode frame attribute on hwnd.
func SetWindowDarkFrame(hwnd uintptr, dark bool) error {
	if hwnd == 0 {
		return fmt.Errorf("hwnd is zero")
	}
	var value int32
	if dark {
		value = 1
	}
	hr, _, _ := procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaUseImmersiveDarkMode,
		uintptr(unsafe.Pointer(&value)),
		unsafe.Sizeof(value),
	)
	if hr != 0 {
		return fmt.Errorf("DwmSetWindowAttribute(DWMWA_USE_IMMERSIVE_DARK_MODE) failed: HRESULT 0x%08X", uint32(hr))
	}
	return nil
}
