//go:build windows

package win32

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// ReadRegistryString reads a string value (REG_SZ or REG_EXPAND_SZ) from the given registry root and subkey.
// It tries the default view first, then WOW64_64KEY and WOW64_32KEY.
func ReadRegistryString(root registry.Key, subKey, valueName string) (string, error) {
	views := []uint32{
		registry.QUERY_VALUE,
		registry.QUERY_VALUE | registry.WOW64_64KEY,
		registry.QUERY_VALUE | registry.WOW64_32KEY,
	}

	var lastErr error
	for _, access := range views {
		k, err := registry.OpenKey(root, subKey, access)
		if err != nil {
			lastErr = err
			continue
		}
		val, _, err := k.GetStringValue(valueName)
		_ = k.Close()
		if err == nil {
			return val, nil
		}
		lastErr = err
	}
	return "", fmt.Errorf("registry %s\\%s: %w", subKey, valueName, lastErr)
}

// ReadRegistryStringAny searches multiple roots and subkeys (including WOW6432Node variants for HKLM)
// and returns the first non-empty string value found.
func ReadRegistryStringAny(roots []registry.Key, subKeys []string, valueName string) (string, bool) {
	for _, root := range roots {
		for _, subKey := range subKeys {
			if val, err := ReadRegistryString(root, subKey, valueName); err == nil {
				if trimmed := strings.TrimSpace(val); trimmed != "" {
					return trimmed, true
				}
			}
			if root == registry.LOCAL_MACHINE && strings.HasPrefix(strings.ToUpper(subKey), `SOFTWARE\`) &&
				!strings.HasPrefix(strings.ToUpper(subKey), `SOFTWARE\WOW6432NODE\`) {
				wowKey := `SOFTWARE\WOW6432Node\` + subKey[len(`SOFTWARE\`):]
				if val, err := ReadRegistryString(root, wowKey, valueName); err == nil {
					if trimmed := strings.TrimSpace(val); trimmed != "" {
						return trimmed, true
					}
				}
			}
		}
	}
	return "", false
}

// ListRegistrySubKeys lists immediate child subkey names under root\subKey.
// Results are deduplicated across 64-bit and 32-bit registry views.
func ListRegistrySubKeys(root registry.Key, subKey string) ([]string, error) {
	views := []uint32{
		registry.ENUMERATE_SUB_KEYS | registry.QUERY_VALUE,
		registry.ENUMERATE_SUB_KEYS | registry.QUERY_VALUE | registry.WOW64_64KEY,
		registry.ENUMERATE_SUB_KEYS | registry.QUERY_VALUE | registry.WOW64_32KEY,
	}

	seen := make(map[string]struct{})
	var out []string
	var lastErr error
	foundAny := false

	for _, access := range views {
		k, err := registry.OpenKey(root, subKey, access)
		if err != nil {
			lastErr = err
			continue
		}
		names, err := k.ReadSubKeyNames(-1)
		_ = k.Close()
		if err != nil {
			lastErr = err
			continue
		}
		foundAny = true
		for _, name := range names {
			if _, ok := seen[name]; !ok {
				seen[name] = struct{}{}
				out = append(out, name)
			}
		}
	}

	if !foundAny && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}
