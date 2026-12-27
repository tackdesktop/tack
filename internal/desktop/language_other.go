//go:build !darwin

package desktop

import (
	"os"
	"strings"
)

// Language is the language the person set the system to ("pt-BR"), or "".
func Language() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v, _, _ := strings.Cut(os.Getenv(k), "."); v != "" && v != "C" && v != "POSIX" {
			return strings.ReplaceAll(v, "_", "-")
		}
	}
	return ""
}
