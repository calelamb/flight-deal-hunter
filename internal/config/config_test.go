package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFileAndFlagOverridePrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{"origins":["DEN"],"window_days":7,"db_path":"from-file.db","standout_threshold_usd":99}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := Defaults()
	if err := LoadFile(&cfg, path); err != nil {
		t.Fatal(err)
	}
	if cfg.WindowDays != 7 || cfg.DBPath != "from-file.db" || len(cfg.Origins) != 1 || cfg.Origins[0] != "DEN" {
		t.Fatalf("file values not applied: %+v", cfg)
	}
	// Explicit CLI values win over the file; unset CLI values do not.
	cfg.Apply(Overrides{WindowDays: 3, HasWindowDays: true, Origins: SplitList("pvu, slc")})
	if cfg.WindowDays != 3 {
		t.Errorf("flag should win over file: days=%d", cfg.WindowDays)
	}
	if cfg.DBPath != "from-file.db" {
		t.Errorf("unset flag must not clobber file value: %q", cfg.DBPath)
	}
	if len(cfg.Origins) != 2 || cfg.Origins[0] != "PVU" || cfg.Origins[1] != "SLC" {
		t.Errorf("origins override: %v", cfg.Origins)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("validate: %v", err)
	}
}

func TestLoadFileMissingExplicitPathErrors(t *testing.T) {
	cfg := Defaults()
	if err := LoadFile(&cfg, filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Fatal("expected error for missing explicit config path")
	}
	if err := LoadFile(&cfg, ""); err != nil {
		t.Errorf("empty path must be a no-op: %v", err)
	}
}

func TestSplitList(t *testing.T) {
	if got := SplitList(" las, ,den "); len(got) != 2 || got[0] != "LAS" || got[1] != "DEN" {
		t.Errorf("SplitList: %v", got)
	}
	if got := SplitList(""); got != nil {
		t.Errorf("empty SplitList should be nil, got %v", got)
	}
}
