package config

import "testing"

func TestLoadAlertConfigDefaultsAndOverrides(t *testing.T) {
	t.Setenv("PG_PUBLIC_URL", "")
	t.Setenv("PG_RETENTION_INCIDENT_DAYS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.PublicURL != "" {
		t.Fatalf("expected empty PublicURL, got %q", cfg.PublicURL)
	}
	if cfg.RetentionIncidentDays != 90 {
		t.Fatalf("expected default RetentionIncidentDays=90, got %d", cfg.RetentionIncidentDays)
	}

	t.Setenv("PG_PUBLIC_URL", "  https://pulse.example.com/// ")
	t.Setenv("PG_RETENTION_INCIDENT_DAYS", "45")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load override: %v", err)
	}
	if cfg.PublicURL != "https://pulse.example.com" {
		t.Fatalf("expected trimmed PublicURL, got %q", cfg.PublicURL)
	}
	if cfg.RetentionIncidentDays != 45 {
		t.Fatalf("expected RetentionIncidentDays=45, got %d", cfg.RetentionIncidentDays)
	}

	// Non-positive value falls back to 90.
	t.Setenv("PG_RETENTION_INCIDENT_DAYS", "0")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load zero retention: %v", err)
	}
	if cfg.RetentionIncidentDays != 90 {
		t.Fatalf("expected fallback RetentionIncidentDays=90 for 0, got %d", cfg.RetentionIncidentDays)
	}
}
