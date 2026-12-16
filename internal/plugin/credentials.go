package plugin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// CredentialSource resolves a credential name to its secret.
type CredentialSource interface {
	// Lookup returns the secret, or false when the user has not provided it.
	Lookup(name string) (string, bool, error)

	// Hint tells the user how to provide a missing credential.
	Hint(name string) string
}

// EnvAndFileCredentials reads ORC_CREDENTIAL_<NAME> from the environment,
// then the credentials map in a YAML file:
//
//	credentials:
//	  layer: sk-...
type EnvAndFileCredentials struct {
	File string
}

// DefaultCredentials reads the environment and ~/.config/orc/credentials.yaml.
func DefaultCredentials() (*EnvAndFileCredentials, error) {
	dir, err := ConfigDir()
	if err != nil {
		return nil, err
	}

	return &EnvAndFileCredentials{File: filepath.Join(dir, "credentials.yaml")}, nil
}

// EnvVar is the environment variable that holds a credential.
func EnvVar(name string) string {
	return "ORC_CREDENTIAL_" + strings.ToUpper(name)
}

func (c *EnvAndFileCredentials) Lookup(name string) (string, bool, error) {
	if secret := os.Getenv(EnvVar(name)); secret != "" {
		return secret, true, nil
	}

	if c.File == "" {
		return "", false, nil
	}

	data, err := os.ReadFile(c.File)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}

	var file struct {
		Credentials map[string]string `yaml:"credentials"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return "", false, fmt.Errorf("%s: %w", c.File, err)
	}

	secret, ok := file.Credentials[name]

	return secret, ok && secret != "", nil
}

func (c *EnvAndFileCredentials) Hint(name string) string {
	return fmt.Sprintf("set %s, or add %s under credentials in %s", EnvVar(name), name, c.File)
}
