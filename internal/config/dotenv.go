package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// loadDotEnv loads the variables of a .env file into the process environment.
// Variables that already exist in the environment are not overwritten: the real environment wins.
// A file that does not exist is not an error.
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		key, value, ok, err := parseDotEnvLine(sc.Text())
		if err != nil {
			return fmt.Errorf("%s:%d: %w", path, n, err)
		}
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// parseDotEnvLine parses a KEY=VALUE line. It accepts the "export " prefix, single or double quotes
// and comments at the end of unquoted lines. It returns ok=false for empty lines or comments.
func parseDotEnvLine(line string) (key, value string, ok bool, err error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false, nil
	}
	line = strings.TrimPrefix(line, "export ")

	k, v, found := strings.Cut(line, "=")
	if !found {
		return "", "", false, errors.New("expected KEY=VALUE")
	}
	key = strings.TrimSpace(k)
	if key == "" || strings.ContainsAny(key, " \t") {
		return "", "", false, fmt.Errorf("invalid variable name %q", key)
	}

	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		quote := v[0]
		end := strings.LastIndexByte(v, quote)
		if end == 0 {
			return "", "", false, fmt.Errorf("unclosed quote in %s", key)
		}
		value = v[1:end]
		if quote == '"' {
			value = strings.NewReplacer(`\n`, "\n", `\"`, `"`, `\\`, `\`).Replace(value)
		}
		return key, value, true, nil
	}
	// Sin comillas: un " #" inicia un comentario.
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	return key, strings.TrimSpace(v), true, nil
}
