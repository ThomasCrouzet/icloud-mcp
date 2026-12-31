package onboard

import (
	"fmt"
	"sort"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// LoadEnvironment loads the server configuration of one generated environment
// with the same loader, the same deleted credential source, and the same
// placeholder secret as ValidateEnvironment. No store is read and no secret is
// resolved. The config command reads the effective capability plan from the
// result for its --explain preflight. Keep this mirror of ValidateEnvironment
// in sync with it.
func LoadEnvironment(variables []Variable) (*config.Config, error) {
	values := make(map[string]string, len(variables)+1)
	for _, variable := range variables {
		values[variable.Name] = variable.Value
	}
	delete(values, envCredentialSource)
	values[envValidationPassword] = validationSecret
	return config.LoadFrom(func(key string) string { return values[key] })
}

// WithVariable returns a copy of one generated configuration with one extra
// environment variable. A variable of the same name is replaced. The extended
// environment is validated with the server loader and the host block is
// rendered again, so an unusable configuration is never printed or written.
func WithVariable(generated Generated, variable Variable) (Generated, error) {
	env := make([]Variable, 0, len(generated.Env)+1)
	replaced := false
	for _, existing := range generated.Env {
		if existing.Name == variable.Name {
			env = append(env, variable)
			replaced = true
			continue
		}
		env = append(env, existing)
	}
	if !replaced {
		env = append(env, variable)
	}
	sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
	if _, err := LoadEnvironment(env); err != nil {
		return Generated{}, fmt.Errorf("the generated configuration fails server validation: %w", err)
	}
	entry := Entry{Name: generated.Entry.Name, Command: generated.Entry.Command, Env: env}
	block, err := generated.Host.Render(entry)
	if err != nil {
		return Generated{}, err
	}
	generated.Env = env
	generated.Entry = entry
	generated.Block = block
	return generated, nil
}
