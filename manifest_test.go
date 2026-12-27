package main

import (
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"slices"
	"testing"
)

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile("antresol-addon.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID          string            `json:"id"`
		Name        map[string]string `json:"name"`
		Contract    int               `json:"contract"`
		MinCore     string            `json:"minCore"`
		Access      string            `json:"access"`
		Permissions []string          `json:"permissions"`
		Hooks       []string          `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != "portal" || m.Contract != 1 || m.Access != "adults" {
		t.Errorf("id %q, contract %d, access %q", m.ID, m.Contract, m.Access)
	}
	if want := []string{"metadata"}; !slices.Equal(m.Permissions, want) {
		t.Errorf("permissions = %q, want %q", m.Permissions, want)
	}
	name := map[string]string{"ru": "Медиатека провайдера", "en": "Provider Library"}
	if !maps.Equal(m.Name, name) {
		t.Errorf("name = %q", m.Name)
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(m.MinCore) {
		t.Errorf("minCore = %q, want X.Y.Z", m.MinCore)
	}
	// exactly those main registers
	if want := []string{"ways.offers"}; !slices.Equal(m.Hooks, want) {
		t.Errorf("hooks = %q, want %q", m.Hooks, want)
	}
}
