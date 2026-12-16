package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Match one dotenv assignment at a time. Quoted values may span lines or
// contain '#'. Never expand variables or run shell commands.
var assignment = regexp.MustCompile(
	`^(?:export[ \t]+)?([\w.-]+)(?:[ \t]*=|:[ \t])[ \t]*` +
		`('(?:\\'|[^'])*'|"(?:\\"|[^"])*"|\x60(?:\\\x60|[^\x60])*\x60|[^'"\x60# \t\n][^#\n]*)?` +
		`[ \t]*(?:#[^\n]*)?(?:\n|$)`,
)

func readEnv(path string) (map[string]string, error) {
	env := make(map[string]string)
	data, err := readFile(path, 64<<10)
	if errors.Is(err, os.ErrNotExist) {
		return env, nil
	}
	if err != nil {
		return nil, fmt.Errorf(".env: %w", err)
	}
	src := strings.TrimPrefix(string(data), "\uFEFF")
	src = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(src)
	for line := 1; len(src) > 0; {
		src = strings.TrimLeft(src, " \t")
		if src == "" || src[0] == '#' || src[0] == '\n' {
			_, src, _ = strings.Cut(src, "\n")
			line++
			continue
		}
		match := assignment.FindStringSubmatch(src)
		if match == nil {
			return nil, fmt.Errorf(".env: invalid assignment on line %d", line)
		}
		value := match[2]
		if len(value) >= 2 && strings.ContainsRune("'\"\x60", rune(value[0])) {
			quote := value[0]
			value = value[1 : len(value)-1]
			if quote == '"' {
				value = strings.NewReplacer(`\n`, "\n", `\r`, "\r").Replace(value)
			}
		} else {
			value = strings.TrimSpace(value)
		}
		env[match[1]] = value
		line += strings.Count(match[0], "\n")
		src = src[len(match[0]):]
	}
	return env, nil
}
