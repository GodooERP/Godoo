package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigFileParsingDetails(t *testing.T) {
	path := writeConf(t, strings.Join([]string{
		"; leading comment",
		"# another comment",
		"[other]",
		"ignored_key = 1",
		"[OPTIONS]",
		"db_name : godoo_backend",
		"db_user =  godoo  ",
		"db_password=123",
		"addons_path = ./a, ./b ,, ./c",
		"db_list = yes",
		"admin_passwd = master",
		"redis_host = cache.local",
		"redis_port = 6380",
		"redis_password = secret",
		"db_template = template1",
		"logrotate = true",
		"no_equal_line",
		"",
	}, "\n"))
	cfg, err := Load([]string{"-c", path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBName != "godoo_backend" || cfg.DBUser != "godoo" || cfg.DBPassword != "123" {
		t.Fatalf("basic file values wrong: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.AddonsPath, []string{"./a", "./b", "./c"}) {
		t.Fatalf("AddonsPath = %v", cfg.AddonsPath)
	}
	if !cfg.DBList || cfg.AdminPasswd != "master" || cfg.DBPort != 5432 {
		t.Fatalf("bool/admin/defaults wrong: %+v", cfg)
	}
	if cfg.RedisHost != "cache.local" || cfg.RedisPort != 6380 || cfg.RedisPassword != "secret" {
		t.Fatalf("redis file values wrong: %+v", cfg)
	}
	if cfg.DBTemplate != "template1" || cfg.LogLevel != "info" {
		t.Fatalf("template/log defaults wrong: %+v", cfg)
	}
	if cfg.Raw["logrotate"] != "true" {
		t.Fatalf("known-but-unparsed option must be stored raw: %v", cfg.Raw)
	}
	if _, leaked := cfg.Raw["ignored_key"]; leaked {
		t.Fatalf("options outside [options] must be ignored: %v", cfg.Raw)
	}
}

func TestConfigFileInvalidValues(t *testing.T) {
	base := "db_name = godoo_backend\ndb_user = godoo\n"
	cases := []struct {
		name string
		body string
		want string
	}{
		{"bad http_port", "http_port = nope", "invalid http_port"},
		{"bad db_port", "db_port = nope", "invalid db_port"},
		{"bad redis_port", "redis_port = nope", "invalid redis_port"},
		{"bad db_list", "db_list = maybe", "invalid db_list"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeConf(t, "[options]\n"+base+tc.body+"\n")
			_, err := Load([]string{"-c", path})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestValidateErrors(t *testing.T) {
	base := []string{"-d", "godoo_backend", "-r", "godoo"}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"http port low", append(base, "-p", "0"), "invalid http_port"},
		{"http port high", append(base, "-p", "70000"), "invalid http_port"},
		{"db port low", append(base, "-db_port", "0"), "invalid db_port"},
		{"redis port high", append(base, "-redis_port", "99999"), "invalid redis_port"},
		{"missing db user", []string{"-d", "godoo_backend"}, "db_user is required"},
		{"empty db name", []string{"-d", "", "-r", "godoo"}, "-d/--database is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			_, err := Load(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestCLIAliasesAndPrecedence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := writeConf(t, "[options]\ndb_name = fromfile\ndb_user = fileuser\nhttp_port = 8071\n")
	cfg, err := Load([]string{
		"-c", path,
		"--database", "clidb",
		"--db_user", "cliuser",
		"-db_password", "clipass",
		"-http-port", "8072",
		"-db_port", "5433",
		"-log-level", "debug",
		"-addons_path", "x,y",
		"-admin_passwd", "master",
		"-redis_host", "rhost",
		"-redis_port", "6381",
		"-redis_password", "rpass",
		"-db-list",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBName != "clidb" || cfg.DBUser != "cliuser" || cfg.DBPassword != "clipass" {
		t.Fatalf("CLI db args wrong: %+v", cfg)
	}
	if cfg.HTTPPort != 8072 || cfg.DBPort != 5433 || cfg.LogLevel != "debug" {
		t.Fatalf("CLI port/log args wrong: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.AddonsPath, []string{"x", "y"}) {
		t.Fatalf("CLI AddonsPath = %v", cfg.AddonsPath)
	}
	if !cfg.DBList || cfg.AdminPasswd != "master" {
		t.Fatalf("CLI bool/admin args wrong: %+v", cfg)
	}
	if cfg.RedisHost != "rhost" || cfg.RedisPort != 6381 || cfg.RedisPassword != "rpass" {
		t.Fatalf("CLI redis args wrong: %+v", cfg)
	}
	if cfg.ConfigPath != path {
		t.Fatalf("ConfigPath = %q, want %q", cfg.ConfigPath, path)
	}
}

func TestCLIArgumentErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := Load([]string{"-d", "x", "-r", "u", "stray"}); err == nil ||
		!strings.Contains(err.Error(), "unrecognized parameters") {
		t.Fatalf("positional args err = %v", err)
	}
	if _, err := Load([]string{"--no-such-flag"}); err == nil {
		t.Fatal("unknown flag must error")
	}
}

func TestHomeOdoorcDiscoveryAndExplicitConfigOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	homeConf := filepath.Join(home, ".odoorc")
	content := "[options]\ndb_name = homedb\ndb_user = homeuser\nhttp_port = 8088\n"
	if err := os.WriteFile(homeConf, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigPath != homeConf || cfg.DBName != "homedb" ||
		cfg.DBUser != "homeuser" || cfg.HTTPPort != 8088 {
		t.Fatalf("home .odoorc not applied: %+v", cfg)
	}

	explicit := writeConf(t, "[options]\ndb_name = explicitdb\ndb_user = explicituser\n")
	cfg, err = Load([]string{"-c", explicit})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigPath != explicit || cfg.DBName != "explicitdb" || cfg.HTTPPort != 8070 {
		t.Fatalf("explicit -c must replace home config: %+v", cfg)
	}
}

func TestParseBoolAndSplitList(t *testing.T) {
	for _, s := range []string{"true", "1", "yes", "on", " TRUE "} {
		if b, err := parseBool(s); err != nil || !b {
			t.Fatalf("parseBool(%q) = %v, %v", s, b, err)
		}
	}
	for _, s := range []string{"false", "0", "no", "off", "", "  "} {
		if b, err := parseBool(s); err != nil || b {
			t.Fatalf("parseBool(%q) = %v, %v", s, b, err)
		}
	}
	if _, err := parseBool("maybe"); err == nil {
		t.Fatal("parseBool(maybe) must error")
	}
	if got := splitList(" a , , b "); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("splitList = %v", got)
	}
	if got := splitList(""); len(got) != 0 {
		t.Fatalf("splitList empty = %v", got)
	}
}

func TestDefaults(t *testing.T) {
	d := Defaults()
	if d.HTTPPort != 8070 || d.DBHost != "127.0.0.1" || d.DBPort != 5432 ||
		d.LogLevel != "info" || d.DBTemplate != "template0" ||
		d.RedisHost != "127.0.0.1" || d.RedisPort != 6379 || d.Raw == nil {
		t.Fatalf("Defaults = %+v", d)
	}
}
