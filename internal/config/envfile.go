package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var envPlaceholderRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}`)

// LoadEnvFile parses a .env file and sets any variables that are not already
// defined in the current process environment. If explicit is false and the file
// does not exist, it returns nil.
func LoadEnvFile(path string, explicit bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return nil
		}
		return fmt.Errorf("read env file %q: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("invalid line %d in %q: expected KEY=VALUE", lineNo, path)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return fmt.Errorf("invalid line %d in %q: empty variable name", lineNo, path)
		}
		val = unquoteEnvValue(strings.TrimSpace(val))

		// Preserve existing OS environment variables (higher precedence than .env files).
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan env file %q: %w", path, err)
	}
	return nil
}

func unquoteEnvValue(v string) string {
	if len(v) >= 2 {
		if v[0] == '"' && v[len(v)-1] == '"' {
			inner := v[1 : len(v)-1]
			inner = strings.ReplaceAll(inner, `\n`, "\n")
			inner = strings.ReplaceAll(inner, `\"`, `"`)
			return inner
		}
		if v[0] == '\'' && v[len(v)-1] == '\'' {
			return v[1 : len(v)-1]
		}
	}
	// Strip inline unquoted comments preceded by whitespace.
	if idx := strings.Index(v, " #"); idx >= 0 {
		v = strings.TrimSpace(v[:idx])
	}
	return v
}

// ExpandEnvPlaceholders substitutes ${VAR} and ${VAR:-default} in YAML bytes
// using process environment variables.
func ExpandEnvPlaceholders(data []byte) []byte {
	return envPlaceholderRe.ReplaceAllFunc(data, func(match []byte) []byte {
		sub := envPlaceholderRe.FindSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		key := string(sub[1])
		if val, ok := os.LookupEnv(key); ok {
			return []byte(val)
		}
		if len(sub) >= 3 && sub[2] != nil {
			return sub[2]
		}
		return match
	})
}
