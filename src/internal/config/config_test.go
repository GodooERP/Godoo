package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeConf(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "console.conf")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaultsWithoutFile(t *testing.T) {
	// No -c and no ~/.odoorc interference: point HOME-like discovery at the
	// temp dir by using explicit -d only; if a real ~/.odoorc exists this
	// test could pick it up, so assert only the port default when unset
	// via CLI by checking HTTPPort range validity instead.
	cfg, err := Load([]string{"-d", "godoo_backend", "-r", "godoo"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBName != "godoo_backend" {
		t.Fatalf("DBName = %q", cfg.DBName)
	}
	if cfg.HTTPPort < 1 || cfg.HTTPPort > 65535 {
		t.Fatalf("HTTPPort = %d", cfg.HTTPPort)
	}
}

func TestFileThenCLIPrecedence(t *testing.T) {
	path := writeConf(t, "[options]\nhttp_port = 8070\ndb_user = godoo\ndb_password = 123\nlog_level = debug\n")
	cfg, err := Load([]string{"-c", path, "-d", "godoo_backend"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPPort != 8070 || cfg.DBUser != "godoo" || cfg.LogLevel != "debug" {
		t.Fatalf("from file: %+v", cfg)
	}
	cfg, err = Load([]string{"-c", path, "-d", "godoo_backend", "-p", "9999"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPPort != 9999 {
		t.Fatalf("CLI must override file: HTTPPort = %d", cfg.HTTPPort)
	}
}

func TestXMLRPCPortAliasOnlyWithoutHTTPPort(t *testing.T) {
	path := writeConf(t, "[options]\nxmlrpc_port = 8069\ndb_user = godoo\n")
	cfg, err := Load([]string{"-c", path, "-d", "godoo_backend"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPPort != 8069 {
		t.Fatalf("xmlrpc_port alias: HTTPPort = %d, want 8069", cfg.HTTPPort)
	}
	path = writeConf(t, "[options]\nxmlrpc_port = 8069\nhttp_port = 8070\ndb_user = godoo\n")
	cfg, err = Load([]string{"-c", path, "-d", "godoo_backend"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPPort != 8070 {
		t.Fatalf("http_port must beat xmlrpc_port: HTTPPort = %d", cfg.HTTPPort)
	}
}

func TestMissingExplicitConfigErrors(t *testing.T) {
	if _, err := Load([]string{"-c", filepath.Join(t.TempDir(), "nope.conf"), "-d", "godoo_backend"}); err == nil {
		t.Fatal("expected error for missing -c file")
	}
}

func TestSingleDatabaseRequired(t *testing.T) {
	path := writeConf(t, "[options]\ndb_user = godoo\n")
	if _, err := Load([]string{"-c", path}); err == nil {
		t.Fatal("expected error without -d")
	}
	if _, err := Load([]string{"-c", path, "-d", "a,b"}); err == nil {
		t.Fatal("expected error for multiple -d names")
	}
}

func TestUnknownOptionWarnsAndStored(t *testing.T) {
	path := writeConf(t, "[options]\ndb_user = godoo\nsome_future_key = x\n")
	cfg, err := Load([]string{"-c", path, "-d", "godoo_backend"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings) == 0 {
		t.Fatal("expected warning for unknown option")
	}
	if cfg.Raw["some_future_key"] != "x" {
		t.Fatalf("unknown option not stored raw: %v", cfg.Raw)
	}
}
