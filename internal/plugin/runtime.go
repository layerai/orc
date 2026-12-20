package plugin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	extism "github.com/extism/go-sdk"
	"github.com/tetratelabs/wazero"

	"github.com/layerai/orc/internal/storage"
)

// Limits applied to every plugin call.
const (
	DefaultTimeout     = 60 * time.Second
	DefaultMemoryBytes = 512 << 20
	wasmPageBytes      = 64 << 10
)

// Runtime compiles plugins and caches the compiled code on disk, so a plugin
// version is compiled once per machine rather than on every run.
type Runtime struct {
	cache wazero.CompilationCache
}

// NewRuntime opens the compilation cache under cacheDir/compiled.
func NewRuntime(cacheDir string) (*Runtime, error) {
	dir := filepath.Join(cacheDir, "compiled")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	cache, err := wazero.NewCompilationCacheWithDir(dir)
	if err != nil {
		return nil, fmt.Errorf("opening the plugin compilation cache: %w", err)
	}

	return &Runtime{cache: cache}, nil
}

// Host is what host functions need from the engine.
type Host struct {
	Storage     storage.Storage
	Credentials CredentialSource

	// Log receives orc_log lines.
	Log io.Writer

	// HTTP is the client for orc_http and orc_store_fetch. Its redirect policy
	// is replaced so a redirect cannot leave the approved hosts.
	HTTP *http.Client
}

// Options configures one loaded plugin.
type Options struct {
	Name string

	// Permissions are the approved hosts and credentials. A plugin loaded only
	// to describe itself gets none.
	Permissions Permissions

	// Config is the plugin's config block from project.yaml.
	Config map[string]any

	Timeout     time.Duration
	MemoryBytes int
}

// Plugin is a compiled plugin. Each call runs in a fresh instance, so calls
// may run in parallel and never share state.
type Plugin struct {
	name     string
	compiled *extism.CompiledPlugin
	host     *hostFunctions
}

// Load compiles a plugin, or reads it from the compilation cache.
func (r *Runtime) Load(ctx context.Context, wasm []byte, opts Options, host *Host) (*Plugin, error) {
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.MemoryBytes == 0 {
		opts.MemoryBytes = DefaultMemoryBytes
	}

	config, err := stringConfig(opts.Config)
	if err != nil {
		return nil, fmt.Errorf("plugin %s config: %w", opts.Name, err)
	}

	// No allowed_hosts and no allowed_paths: Extism's own HTTP and filesystem
	// access stay off, and the plugin reaches out only through host functions.
	manifest := extism.Manifest{
		Wasm:    []extism.Wasm{extism.WasmData{Data: wasm, Name: opts.Name}},
		Config:  config,
		Timeout: uint64(opts.Timeout.Milliseconds()),
		Memory:  &extism.ManifestMemory{MaxPages: uint32(opts.MemoryBytes / wasmPageBytes)},
	}

	pluginConfig := extism.PluginConfig{
		EnableWasi:    true,
		RuntimeConfig: wazero.NewRuntimeConfigCompiler().WithCompilationCache(r.cache).WithCloseOnContextDone(true),
	}

	h := &hostFunctions{name: opts.Name, permissions: opts.Permissions, host: host}

	compiled, err := extism.NewCompiledPlugin(ctx, manifest, pluginConfig, h.functions())
	if err != nil {
		return nil, fmt.Errorf("loading plugin %s: %w", opts.Name, err)
	}

	return &Plugin{name: opts.Name, compiled: compiled, host: h}, nil
}

// Close releases the compiled plugin.
func (p *Plugin) Close(ctx context.Context) error {
	return p.compiled.Close(ctx)
}

// Call runs one plugin function: input is sent as JSON, and the JSON output
// is decoded into output when it is not nil.
func (p *Plugin) Call(ctx context.Context, function string, input, output any) error {
	in, err := json.Marshal(input)
	if err != nil {
		return err
	}

	instance, err := p.compiled.Instance(ctx, extism.PluginInstanceConfig{ModuleConfig: moduleConfig()})
	if err != nil {
		if missing := missingHostFunction(err); missing != "" {
			return fmt.Errorf("plugin %s calls the host function %s, which this version of orc does not provide: upgrade orc", p.name, missing)
		}
		return fmt.Errorf("starting plugin %s: %w", p.name, err)
	}
	defer func() { _ = instance.Close(ctx) }()

	if !instance.FunctionExists(function) {
		return &CallError{Plugin: p.name, Function: function, Err: &Error{Code: CodeNotFound, Message: "the plugin does not export " + function}}
	}

	_, out, err := instance.CallWithContext(ctx, function, in)
	if err != nil {
		return &CallError{Plugin: p.name, Function: function, Err: parseCallError(err)}
	}

	if output == nil {
		return nil
	}

	if err := json.Unmarshal(out, output); err != nil {
		return &CallError{Plugin: p.name, Function: function, Err: &Error{Code: CodeInternal, Message: "the plugin returned invalid JSON: " + err.Error()}}
	}

	return nil
}

// Describe calls the plugin's describe function and checks the result.
func (p *Plugin) Describe(ctx context.Context) (*Description, error) {
	var d Description
	if err := p.Call(ctx, "describe", struct{}{}, &d); err != nil {
		return nil, err
	}

	if err := d.Check(); err != nil {
		return nil, fmt.Errorf("plugin %s: %w", p.name, err)
	}

	return &d, nil
}

// moduleConfig gives each instance the real clock, sleep and crypto-grade
// random numbers; wazero's defaults are a fixed clock and a seeded source.
// There is still no filesystem and no environment.
func moduleConfig() wazero.ModuleConfig {
	return wazero.NewModuleConfig().
		WithSysWalltime().
		WithSysNanotime().
		WithSysNanosleep().
		WithRandSource(rand.Reader)
}

// stringConfig turns a project's plugin config into Extism's string map:
// strings stay as they are, anything else is passed as JSON.
func stringConfig(config map[string]any) (map[string]string, error) {
	out := make(map[string]string, len(config))

	for key, value := range config {
		if s, ok := value.(string); ok {
			out[key] = s
			continue
		}

		data, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		out[key] = string(data)
	}

	return out, nil
}

// missingHostFunction returns the orc host function a plugin imports that
// this orc lacks, as wazero reports it, so a plugin built for a newer orc
// fails with what to do about it.
func missingHostFunction(err error) string {
	_, rest, ok := strings.Cut(err.Error(), `instantiating module: "`)
	if !ok {
		return ""
	}
	name, rest, ok := strings.Cut(rest, `"`)
	if !ok || !strings.HasPrefix(rest, ` is not exported in module "extism:host/user"`) {
		return ""
	}

	return name
}
