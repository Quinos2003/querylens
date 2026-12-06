package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("QUERYLENS_META_DSN", "postgres://meta")
	t.Setenv("QUERYLENS_DATA_DSN", "postgres://data")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxRows != 200 || c.EmbedDim != 1536 || c.StatementTimeout != 5*time.Second {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if len(c.AllowedTables) != 1 || c.AllowedTables[0] != "public.*" {
		t.Fatalf("allowed tables = %v", c.AllowedTables)
	}
}

func TestLoadCollectsAllErrors(t *testing.T) {
	t.Setenv("QUERYLENS_META_DSN", "")
	t.Setenv("QUERYLENS_DATA_DSN", "")
	t.Setenv("QUERYLENS_MAX_ROWS", "-1")
	t.Setenv("QUERYLENS_TRANSPORT", "grpc")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"META_DSN", "DATA_DSN", "MAX_ROWS", "TRANSPORT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %s", err, want)
		}
	}
}

func TestAllowedTablesNormalised(t *testing.T) {
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	t.Setenv("QUERYLENS_ALLOWED_TABLES", " Public.Users , ,sales.* ")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.AllowedTables, "|") != "public.users|sales.*" {
		t.Fatalf("got %v", c.AllowedTables)
	}
}
