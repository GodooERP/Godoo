package orm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Manifest is an addon's manifest.json: metadata DiscoverModules reads to
// find and instantiate registered addon modules. The "package" field is
// informational; factories are registered in code via RegisterModule
// (addon packages' init), never loaded from disk.
type Manifest struct {
	Name    string   `json:"name"`
	Depends []string `json:"depends"`
	Modules []string `json:"modules"`
	Package string   `json:"package"`
}

// ModuleFactory builds one module's definitions.
type ModuleFactory func() *Module

var registeredModules = map[string]ModuleFactory{}

// RegisterModule makes a module factory available to manifest discovery.
func RegisterModule(name string, factory ModuleFactory) {
	if factory == nil {
		panic("cannot register addon module " + name + " with a nil factory")
	}
	registeredModules[name] = factory
}

// DiscoverModules reads addon manifests under addonsRoot and instantiates
// their registered modules. Directories without a manifest.json are
// skipped. It returns the discovered modules keyed by module name (the
// "all" map for LoadRegistry) plus the manifests, for logging.
func DiscoverModules(addonsRoot string) (map[string]*Module, []Manifest, error) {
	entries, err := os.ReadDir(addonsRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("scan addons: %w", err)
	}

	result := map[string]*Module{}
	manifests := []Manifest{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(addonsRoot, entry.Name(), "manifest.json")
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, nil, fmt.Errorf("read %s: %w", path, err)
		}
		var manifest Manifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if manifest.Name == "" || len(manifest.Modules) == 0 {
			return nil, nil, fmt.Errorf("invalid manifest %s", path)
		}

		for _, moduleName := range manifest.Modules {
			factory, ok := registeredModules[moduleName]
			if !ok {
				return nil, nil, fmt.Errorf("module %q from %s is not registered", moduleName, path)
			}
			result[moduleName] = factory()
		}
		manifests = append(manifests, manifest)
	}
	return result, manifests, nil
}

// DiscoverModulesFromRoots discovers modules under several addon roots
// (e.g. ./addons for business modules and ./internal/addons for the
// framework's built-in ones) and merges the results. A module name
// discovered under more than one root is an error.
func DiscoverModulesFromRoots(roots []string) (map[string]*Module, []Manifest, error) {
	result := map[string]*Module{}
	var manifests []Manifest
	for _, root := range roots {
		found, foundManifests, err := DiscoverModules(root)
		if err != nil {
			return nil, nil, err
		}
		for name, mod := range found {
			if _, dup := result[name]; dup {
				return nil, nil, fmt.Errorf("module %q discovered twice (roots %v)", name, roots)
			}
			result[name] = mod
		}
		manifests = append(manifests, foundManifests...)
	}
	return result, manifests, nil
}
