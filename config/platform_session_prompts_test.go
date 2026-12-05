package config

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestPlatformSessionPromptSettingsRoundTrip(t *testing.T) {
	path := writeConfigFixture(t, preservedSettingsFixture)
	patchConfigPath(t, path)
	t.Setenv("SESSION_PROMPT_TEST_VALUE", "must stay out of the prompt")
	custom := " 概括下一步。\n例子用 ${SESSION_PROMPT_TEST_VALUE}。\n"
	disabled := ""
	for _, state := range []struct {
		name string
		text *string
	}{
		{"append", &custom},
		{"disabled", &disabled},
		{"default", nil},
	} {
		t.Run(state.name, func(t *testing.T) {
			update := ProjectSettingsUpdate{PlatformSessionPrompts: map[string]*string{" Telegram ": state.text}}
			if err := SaveProjectSettings("alpha", update); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadPermissive(path)
			if err != nil {
				t.Fatal(err)
			}
			configured := GetProjectConfigDetails("alpha")["platform_configs"].([]map[string]any)[0]
			prompt, present := cfg.Projects[0].PlatformSessionPrompts()["telegram"]
			fromAPI, inAPI := configured[platformSessionPromptOption]
			if state.text == nil {
				if present || inAPI {
					t.Fatalf("reset must remove the option, got %q and %+v", prompt, configured)
				}
			} else if !present || !inAPI || prompt != *state.text || fromAPI != *state.text {
				t.Fatalf("saved prompt = %q, API = %+v, want %q", prompt, configured, *state.text)
			}
		})
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != preservedSettingsFixture {
		t.Fatalf("round trip changed unrelated TOML:\n%s", after)
	}
	if _, err := os.Stat(path + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("session prompt settings unexpectedly used a full-file rewrite: %v", err)
	}
}

func TestAddPlatformRejectsInvalidSessionPromptOptions(t *testing.T) {
	path := writeConfigFixture(t, preservedSettingsFixture)
	patchConfigPath(t, path)
	for _, platform := range []PlatformConfig{
		{Type: "slack", Options: map[string]any{platformSessionPromptOption: true}},
		{Type: "telegram", Options: map[string]any{platformSessionPromptOption: "second conflicting entry"}},
	} {
		if err := AddPlatformToProject("alpha", platform, "", ""); err == nil {
			t.Fatalf("added platform with invalid session prompt: %+v", platform)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != preservedSettingsFixture {
		t.Fatalf("rejected platform changed config: %v", err)
	}
}

func TestPlatformSessionPromptValidation(t *testing.T) {
	duplicateTypes := strings.Replace(preservedSettingsFixture, "[[projects]]\nname = \"beta\"", "[[projects.platforms]]\ntype = \"telegram\"\n\n[[projects]]\nname = \"beta\"", 1)
	t.Run("TOML option must be a string", func(t *testing.T) {
		fixture := strings.Replace(preservedSettingsFixture, `allow_from = "old"`, `session_prompt = true`, 1)
		path := writeConfigFixture(t, fixture)
		_, err := LoadPermissive(path)
		if err == nil || !strings.Contains(err.Error(), "session_prompt must be a string") {
			t.Fatalf("expected session_prompt validation error, got %v", err)
		}
	})
	t.Run("TOML options on ambiguous platform types", func(t *testing.T) {
		path := writeConfigFixture(t, duplicateTypes)
		if _, err := LoadPermissive(path); err != nil {
			t.Fatalf("existing duplicate platform types should keep loading: %v", err)
		}
		fixture := strings.Replace(duplicateTypes, `allow_from = "old"`, `session_prompt = ""`, 1)
		path = writeConfigFixture(t, fixture)
		_, err := LoadPermissive(path)
		if err == nil || !strings.Contains(err.Error(), "session_prompt is ambiguous") {
			t.Fatalf("expected ambiguous prompt validation error, got %v", err)
		}
	})
	t.Run("other platform options still expand environment values", func(t *testing.T) {
		t.Setenv("PLATFORM_TEST_VALUE", "resolved value")
		fixture := strings.Replace(preservedSettingsFixture, `allow_from = "old"`, `allow_from = "${PLATFORM_TEST_VALUE}"`, 1)
		path := writeConfigFixture(t, fixture)
		cfg, err := LoadPermissive(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Projects[0].Platforms[0].Options["allow_from"]; got != "resolved value" {
			t.Fatalf("allow_from = %q", got)
		}
	})
	for _, tt := range []struct {
		name     string
		original string
		updates  map[string]*string
	}{
		{"unknown platform", preservedSettingsFixture, map[string]*string{"slack": nil}},
		{"duplicate platform keys", preservedSettingsFixture, map[string]*string{"telegram": nil, " Telegram ": nil}},
		{"ambiguous platform", duplicateTypes, map[string]*string{"telegram": nil}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfigFixture(t, tt.original)
			patchConfigPath(t, path)
			err := SaveProjectSettings("alpha", ProjectSettingsUpdate{PlatformSessionPrompts: tt.updates})
			if !errors.Is(err, core.ErrInvalidPlatformSessionPrompts) {
				t.Fatalf("expected platform validation error, got %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != tt.original {
				t.Fatalf("rejected update changed config: %v", err)
			}
		})
	}
}
