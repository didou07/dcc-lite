//go:build !windows

package main

import (
	"os"
	"strings"
)

// osLang returns the first language set in LC_ALL, LC_MESSAGES, LANG or LANGUAGE.
func osLang() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
		v := strings.TrimSpace(os.Getenv(k))
		if k == "LANGUAGE" {
			v, _, _ = strings.Cut(v, ":")
		}
		if v == "" || v == "C" || v == "POSIX" || strings.HasPrefix(v, "C.") {
			continue
		}
		return v
	}
	return ""
}
