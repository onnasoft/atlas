package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// loadDotEnv carga las variables de un archivo .env en el entorno del proceso.
// Las variables que ya existen en el entorno no se sobrescriben: el entorno real gana.
// Un archivo que no existe no es un error.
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

// parseDotEnvLine interpreta una línea KEY=VALUE. Acepta el prefijo "export ", comillas simples o dobles
// y comentarios al final de líneas sin comillas. Devuelve ok=false para líneas vacías o comentarios.
func parseDotEnvLine(line string) (key, value string, ok bool, err error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false, nil
	}
	line = strings.TrimPrefix(line, "export ")

	k, v, found := strings.Cut(line, "=")
	if !found {
		return "", "", false, errors.New("se esperaba CLAVE=VALOR")
	}
	key = strings.TrimSpace(k)
	if key == "" || strings.ContainsAny(key, " \t") {
		return "", "", false, fmt.Errorf("nombre de variable inválido %q", key)
	}

	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		quote := v[0]
		end := strings.LastIndexByte(v, quote)
		if end == 0 {
			return "", "", false, fmt.Errorf("comilla sin cerrar en %s", key)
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
