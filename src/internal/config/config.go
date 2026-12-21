// Package config mirrors Odoo's configuration layering
// (odoo/tools/config.py): command line > config file > hardcoded defaults.
// There is deliberately no environment-variable layer.
package config

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds the effective server configuration.
type Config struct {
	ConfigPath string
	DBName     string
	HTTPPort   int
	DBHost     string
	DBPort     int
	DBUser     string
	DBPassword string
	DBList     bool
	DBTemplate string
	LogLevel   string
	AddonsPath []string
	// AdminPasswd is parsed for console.conf compatibility (Odoo master
	// password); the single-database boot flow does not currently use it.
	AdminPasswd string
	// Redis connection for the session store (see internal/session).
	RedisHost     string
	RedisPort     int
	RedisPassword string
	// Raw holds unknown config-file options, stored as-is (like Odoo).
	Raw map[string]string
	// Warnings collected while loading (e.g. unknown options).
	Warnings []string
}

// Defaults mirrors Odoo's hardcoded defaults, except http_port: Godoo
// defaults to 8070 (Python reference uses 8069).
func Defaults() *Config {
	return &Config{
		HTTPPort:   8070,
		DBHost:     "127.0.0.1",
		DBPort:     5432,
		LogLevel:   "info",
		DBTemplate: "template0",
		RedisHost:  "127.0.0.1",
		RedisPort:  6379,
		Raw:        map[string]string{},
	}
}

// knownKeys are config-file options Godoo understands (others warn, like Odoo).
var knownKeys = map[string]bool{
	"admin_passwd": true, "db_host": true, "db_port": true, "db_user": true,
	"db_password": true, "db_name": true, "db_list": true, "db_template": true,
	"http_port": true, "xmlrpc_port": true, "addons_path": true,
	"log_level": true, "logrotate": true, "csv_internal_sep": true,
	"data_dir": true, "server_wide_modules": true, "without_demo": true,
	"with_demo": true,
	"redis_host": true, "redis_port": true, "redis_password": true,
}

// flagName → canonical apply key.
var flagCanonical = map[string]string{
	"c": "config", "config": "config",
	"d": "db_name", "database": "db_name", "db_name": "db_name",
	"p": "http_port", "http-port": "http_port", "http_port": "http_port",
	"db_host": "db_host",
	"db_port": "db_port",
	"r":       "db_user", "db_user": "db_user",
	"w": "db_password", "db_password": "db_password",
	"db_list": "db_list", "db-list": "db_list",
	"log_level": "log_level", "log-level": "log_level",
	"addons_path": "addons_path", "addons-path": "addons_path",
	"admin_passwd": "admin_passwd",
	"redis_host": "redis_host", "redis_port": "redis_port",
	"redis_password": "redis_password",
}

// Load parses args (CLI), then the config file, then applies explicitly-set
// CLI values on top of defaults+file. No environment variables are read.
func Load(args []string) (*Config, error) {
	cfg := Defaults()

	var (
		cliConfigPath  string
		cliDBName      string
		cliHTTPPort    int
		cliDBHost      string
		cliDBPort      int
		cliDBUser      string
		cliDBPassword  string
		cliDBList      bool
		cliLogLevel    string
		cliAddonsPath  string
		cliAdminPasswd string
		cliRedisHost     string
		cliRedisPort     int
		cliRedisPassword string
	)
	cliHTTPPort = cfg.HTTPPort
	cliDBPort = cfg.DBPort
	cliRedisPort = cfg.RedisPort

	fs := flag.NewFlagSet("godoo", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cliConfigPath, "c", "", "config file")
	fs.StringVar(&cliConfigPath, "config", "", "config file")
	fs.StringVar(&cliDBName, "d", "", "database name (single; created at boot if missing)")
	fs.StringVar(&cliDBName, "database", "", "database name")
	fs.StringVar(&cliDBName, "db_name", "", "database name")
	fs.IntVar(&cliHTTPPort, "p", cfg.HTTPPort, "http port")
	fs.IntVar(&cliHTTPPort, "http-port", cfg.HTTPPort, "http port")
	fs.IntVar(&cliHTTPPort, "http_port", cfg.HTTPPort, "http port")
	fs.StringVar(&cliDBHost, "db_host", "", "database host")
	fs.IntVar(&cliDBPort, "db_port", cfg.DBPort, "database port")
	fs.StringVar(&cliDBUser, "r", "", "database user")
	fs.StringVar(&cliDBUser, "db_user", "", "database user")
	fs.StringVar(&cliDBPassword, "w", "", "database password")
	fs.StringVar(&cliDBPassword, "db_password", "", "database password")
	fs.BoolVar(&cliDBList, "db_list", false, "database list mode (unsupported: single database)")
	fs.BoolVar(&cliDBList, "db-list", false, "database list mode (unsupported: single database)")
	fs.StringVar(&cliLogLevel, "log_level", "", "log level")
	fs.StringVar(&cliLogLevel, "log-level", "", "log level")
	fs.StringVar(&cliAddonsPath, "addons_path", "", "addons path (comma-separated, stored for compatibility)")
	fs.StringVar(&cliAddonsPath, "addons-path", "", "addons path (stored for compatibility)")
	fs.StringVar(&cliAdminPasswd, "admin_passwd", "", "admin password (parsed, unused)")
	fs.StringVar(&cliRedisHost, "redis_host", "", "redis host (session store)")
	fs.IntVar(&cliRedisPort, "redis_port", cfg.RedisPort, "redis port (session store)")
	fs.StringVar(&cliRedisPassword, "redis_password", "", "redis password (session store)")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unrecognized parameters: %s", strings.Join(fs.Args(), " "))
	}

	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		if canon, ok := flagCanonical[f.Name]; ok {
			set[canon] = true
		}
	})

	// Config file selection: explicit -c must exist/readable (like Odoo);
	// otherwise mirror Odoo's Linux discovery of ~/.odoorc if present.
	configPath := ""
	if set["config"] {
		configPath = cliConfigPath
		if _, err := os.Stat(configPath); err != nil {
			return nil, fmt.Errorf("the config file %q selected with -c/--config doesn't exist or is not readable, use -s/--save if you want to generate it", configPath)
		}
	} else if home, err := os.UserHomeDir(); err == nil {
		candidate := filepath.Join(home, ".odoorc")
		if _, err := os.Stat(candidate); err == nil {
			configPath = candidate
		}
	}
	cfg.ConfigPath = configPath

	if configPath != "" {
		if err := cfg.loadFile(configPath); err != nil {
			return nil, err
		}
	}

	// Explicit CLI values win over file+defaults (Odoo precedence, minus env).
	if set["db_name"] {
		cfg.DBName = cliDBName
	}
	if set["http_port"] {
		cfg.HTTPPort = cliHTTPPort
	}
	if set["db_host"] {
		cfg.DBHost = cliDBHost
	}
	if set["db_port"] {
		cfg.DBPort = cliDBPort
	}
	if set["db_user"] {
		cfg.DBUser = cliDBUser
	}
	if set["db_password"] {
		cfg.DBPassword = cliDBPassword
	}
	if set["db_list"] {
		cfg.DBList = cliDBList
	}
	if set["log_level"] {
		cfg.LogLevel = cliLogLevel
	}
	if set["addons_path"] {
		cfg.AddonsPath = splitList(cliAddonsPath)
	}
	if set["admin_passwd"] {
		cfg.AdminPasswd = cliAdminPasswd
	}
	if set["redis_host"] {
		cfg.RedisHost = cliRedisHost
	}
	if set["redis_port"] {
		cfg.RedisPort = cliRedisPort
	}
	if set["redis_password"] {
		cfg.RedisPassword = cliRedisPassword
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	names := splitList(c.DBName)
	if len(names) == 0 {
		return fmt.Errorf("-d/--database is required (godoo supports a single database)")
	}
	if len(names) > 1 {
		return fmt.Errorf("godoo supports a single database, got %d names in -d", len(names))
	}
	c.DBName = names[0]
	if c.HTTPPort < 1 || c.HTTPPort > 65535 {
		return fmt.Errorf("invalid http_port %d", c.HTTPPort)
	}
	if c.DBPort < 1 || c.DBPort > 65535 {
		return fmt.Errorf("invalid db_port %d", c.DBPort)
	}
	if c.RedisPort < 1 || c.RedisPort > 65535 {
		return fmt.Errorf("invalid redis_port %d", c.RedisPort)
	}
	if c.DBUser == "" {
		return fmt.Errorf("db_user is required (set it in console.conf or with -r/--db_user)")
	}
	if c.DBTemplate == "" {
		c.DBTemplate = "template0"
	}
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off", "":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", s)
	}
}

// loadFile parses an Odoo-style INI file ([options] section, key = value,
// ';'/'#' comments) into cfg. Unknown keys warn and are stored raw.
func (c *Config) loadFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	section := ""
	values := map[string]string{}
	order := []string{}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		if section != "options" {
			continue
		}
		idx := strings.IndexAny(line, "=:")
		if idx < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		value := strings.TrimSpace(line[idx+1:])
		if _, seen := values[key]; !seen {
			order = append(order, key)
		}
		values[key] = value
	}

	hasHTTP := false
	for _, key := range order {
		value := values[key]
		if !knownKeys[key] {
			c.Warnings = append(c.Warnings, fmt.Sprintf("unknown option %q in the config file at %s, option stored as-is, without parsing", key, path))
			c.Raw[key] = value
			continue
		}
		c.Raw[key] = value
		switch key {
		case "db_name":
			c.DBName = value
		case "http_port":
			n, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("invalid http_port %q in %s", value, path)
			}
			c.HTTPPort = n
			hasHTTP = true
		case "xmlrpc_port":
			// Legacy alias (ignored by Odoo 19): honored only if http_port
			// is not explicitly set in the file.
			if !hasHTTP {
				if n, err := strconv.Atoi(value); err == nil {
					c.HTTPPort = n
				}
			}
		case "db_host":
			c.DBHost = value
		case "db_port":
			n, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("invalid db_port %q in %s", value, path)
			}
			c.DBPort = n
		case "db_user":
			c.DBUser = value
		case "db_password":
			c.DBPassword = value
		case "db_list":
			b, err := parseBool(value)
			if err != nil {
				return fmt.Errorf("invalid db_list %q in %s", value, path)
			}
			c.DBList = b
		case "db_template":
			c.DBTemplate = value
		case "log_level":
			c.LogLevel = value
		case "addons_path":
			c.AddonsPath = splitList(value)
		case "admin_passwd":
			c.AdminPasswd = value
		case "redis_host":
			c.RedisHost = value
		case "redis_port":
			n, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("invalid redis_port %q in %s", value, path)
			}
			c.RedisPort = n
		case "redis_password":
			c.RedisPassword = value
		default:
			// logrotate, csv_internal_sep, data_dir, with/without_demo,
			// server_wide_modules: accepted and stored in Raw.
		}
	}
	return nil
}
