package orm

// SeedFunc installs one module's records (views, menus, actions, demo data)
// at boot. It must be idempotent: boot runs it every time the module is
// active.
type SeedFunc func(*Env) error

var registeredSeeds = map[string]SeedFunc{}

// RegisterSeed binds a module's boot seed to its name (call from the addon
// package's init, next to RegisterModule). cmd/server runs it only while the
// module is enabled.
func RegisterSeed(module string, seed SeedFunc) {
	if seed == nil {
		panic("cannot register nil seed for module " + module)
	}
	registeredSeeds[module] = seed
}

// SeedFor returns the seed registered for module, or nil when the module
// ships no seed.
func SeedFor(module string) SeedFunc {
	return registeredSeeds[module]
}
