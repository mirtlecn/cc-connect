package antigravity

import (
	"context"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestConfiguredModels_BoundaryConditions(t *testing.T) {
	a := &Agent{
		providers: []core.ProviderConfig{
			{Models: []core.ModelOption{{Name: "first"}}},
			{Models: []core.ModelOption{{Name: "second"}}},
		},
	}

	tests := []struct {
		name      string
		activeIdx int
		wantNil   bool
		wantName  string
	}{
		{name: "negative index", activeIdx: -1, wantNil: true},
		{name: "out of range", activeIdx: 2, wantNil: true},
		{name: "valid index", activeIdx: 1, wantName: "second"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a.activeIdx = tt.activeIdx
			got := a.configuredModels()
			if tt.wantNil {
				if got != nil {
					t.Fatalf("configuredModels() = %v, want nil", got)
				}
				return
			}
			if len(got) != 1 || got[0].Name != tt.wantName {
				t.Fatalf("configuredModels() = %v, want %q", got, tt.wantName)
			}
		})
	}
}

func TestGetModel_PrefersActiveProviderModel(t *testing.T) {
	a := writeFakeAgy(t, fakeAgyHelpNew, "").agent()
	a.model = "gemini-2.5-flash"
	a.providers = []core.ProviderConfig{{Name: "google", Model: "gemini-2.5-pro"}}
	a.activeIdx = 0

	if got := a.GetModel(); got != "gemini-2.5-pro" {
		t.Fatalf("GetModel() = %q, want gemini-2.5-pro", got)
	}
}

func TestGetModel_EmptyWhenAgyCannotTakeModel(t *testing.T) {
	// Turns drop --model on this agy, so the configured model must not be
	// reported as the one in use.
	old := writeFakeAgy(t, fakeAgyHelpOld, "").agent()
	old.model = "gemini-3.8-flash"
	if got := old.GetModel(); got != "" {
		t.Fatalf("GetModel() on an agy without --model = %q, want empty", got)
	}
	failed := writeFakeAgy(t, "", "").agent()
	failed.model = "gemini-3.8-flash"
	if got := failed.GetModel(); got != "" {
		t.Fatalf("GetModel() when the probe fails = %q, want empty", got)
	}
	supported := writeFakeAgy(t, fakeAgyHelpNew, "").agent()
	supported.model = "gemini-3.8-flash"
	if got := supported.GetModel(); got != "gemini-3.8-flash" {
		t.Fatalf("GetModel() on an agy with --model = %q, want gemini-3.8-flash", got)
	}
}

func TestGetModel_NoProbeWithoutModel(t *testing.T) {
	cmd := writeFakeAgy(t, fakeAgyHelpNew, "")
	a := cmd.agent()
	if got := a.GetModel(); got != "" {
		t.Fatalf("GetModel() = %q, want empty", got)
	}
	if probes := readLines(t, cmd.configPath+".probes"); len(probes) != 0 {
		t.Fatalf("agy --help ran %d times, want 0 when no model is configured", len(probes))
	}
}

func TestParseAgyModels(t *testing.T) {
	out := "Fetching available models...\n" +
		"gemini-3.8-flash-high\tGemini 3.8 Flash (High)\n" +
		"claude-sonnet-4-6\tClaude Sonnet 4.6 (Thinking)\n" +
		"\n"
	got := parseAgyModels(out)
	if len(got) != 2 {
		t.Fatalf("parseAgyModels = %+v, want 2 models", got)
	}
	if got[0].Name != "gemini-3.8-flash-high" || got[0].Desc != "Gemini 3.8 Flash (High)" {
		t.Fatalf("first model = %+v", got[0])
	}
	if got[1].Name != "claude-sonnet-4-6" {
		t.Fatalf("second model = %+v", got[1])
	}
}

func TestAvailableModels_UsesAgyModelsThroughCmdPrefix(t *testing.T) {
	cmd := newFakeAgyCommand(t, fakeAgyConfig{Models: "Fetching available models...\nmodel-a\tModel A\n"})
	a := cmd.agent()
	got := a.AvailableModels(context.Background())
	if len(got) != 1 || got[0].Name != "model-a" {
		t.Fatalf("AvailableModels = %+v, want model-a from agy through the prefix", got)
	}
}

func TestReasoningEffort(t *testing.T) {
	a := writeFakeAgy(t, "  --effort <low|medium|high>  Reasoning effort\n", "").agent()
	a.SetReasoningEffort("HIGH")
	if got := a.GetReasoningEffort(); got != "high" {
		t.Fatalf("effort = %q, want high", got)
	}
	a.SetReasoningEffort("bogus")
	if got := a.GetReasoningEffort(); got != "" {
		t.Fatalf("effort = %q, want empty for unknown value", got)
	}
}
