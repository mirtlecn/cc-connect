package core

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func messageTriggerStepsConfigRule() MessageTriggerRule {
	return MessageTriggerRule{
		Name: "Workflow", Platform: "feishu", TriggerMode: "direct",
		Groups: []MessageTriggerGroup{{
			Conditions: []MessageTriggerCondition{{Type: "regex", Value: "^start$"}},
		}},
	}
}

func TestMessageTriggerStepsNormalizeInExecutionOrder(t *testing.T) {
	rule := messageTriggerStepsConfigRule()
	rule.Steps = []MessageTriggerStep{
		{Action: " Shell ", Command: " echo before "},
		{Action: "agent", Prompt: " Summarize the request. "},
		{Action: "shell", Command: " echo after "},
	}
	want := []MessageTriggerStep{
		{Action: "shell", Command: "echo before"},
		{Action: "agent", Prompt: "Summarize the request."},
		{Action: "shell", Command: "echo after"},
	}
	normalized, err := NormalizeMessageTriggerRules([]MessageTriggerRule{rule}, []string{"feishu"}, MessageTriggerModel{})
	if err != nil {
		t.Fatal(err)
	}
	if got := normalized[0].actionSteps(); !slices.Equal(got, want) {
		t.Fatalf("steps = %#v, want %#v", got, want)
	}
	if normalized[0].followsUp() {
		t.Fatal("multiple steps were treated as a follow-up")
	}
	if rule.Steps[0].Command != " echo before " {
		t.Fatalf("normalization mutated the source steps: %#v", rule.Steps)
	}
	rule.Steps[0].Command = "changed later"
	if normalized[0].Steps[0].Command != want[0].Command {
		t.Fatal("normalized steps share mutable state with the source")
	}

	encoded, err := json.Marshal(normalized[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["steps"] == nil || fields["action"] != nil || fields["prompt"] != nil || fields["command"] != nil {
		t.Fatalf("unexpected rule shape: %s", encoded)
	}
}

func TestMessageTriggerStepsPreserveLegacyActionAndFollowUp(t *testing.T) {
	for _, explicitSteps := range []bool{false, true} {
		rule := messageTriggerStepsConfigRule()
		agent := MessageTriggerStep{Action: "agent", PSFollowUp: true}
		if explicitSteps {
			rule.Steps = []MessageTriggerStep{agent}
		} else {
			rule.Action, rule.PSFollowUp = "agent", true
		}
		normalized, err := NormalizeMessageTriggerRules([]MessageTriggerRule{rule}, []string{"feishu"}, MessageTriggerModel{})
		if err != nil {
			t.Fatal(err)
		}
		got := normalized[0]
		if (got.Steps != nil) != explicitSteps || !slices.Equal(got.actionSteps(), []MessageTriggerStep{agent}) || !got.followsUp() {
			t.Fatalf("single action did not round-trip: %#v", got)
		}
	}
}

func TestMessageTriggerStepsRejectInvalidCombinations(t *testing.T) {
	shell := MessageTriggerStep{Action: "shell", Command: "echo ready"}
	agent := MessageTriggerStep{Action: "agent"}
	tests := []struct {
		name    string
		steps   []MessageTriggerStep
		legacy  string
		mode    string
		wantErr string
	}{
		{name: "empty steps", steps: []MessageTriggerStep{}, wantErr: "at least one step"},
		{name: "mixed forms", steps: []MessageTriggerStep{shell}, legacy: "agent", wantErr: "steps cannot be combined"},
		{name: "two agent steps", steps: []MessageTriggerStep{agent, shell, agent}, wantErr: "step 3: only one agent step"},
		{name: "unknown action", steps: []MessageTriggerStep{{Action: "other"}}, wantErr: "step 1: action"},
		{name: "blank shell command", steps: []MessageTriggerStep{{Action: "shell", Command: " "}}, wantErr: "command is required"},
		{name: "shell with prompt", steps: []MessageTriggerStep{{Action: "shell", Command: shell.Command, Prompt: "wrong"}}, wantErr: "prompt is only supported"},
		{name: "agent with command", steps: []MessageTriggerStep{{Action: "agent", Command: "wrong"}}, wantErr: "command is only supported"},
		{name: "follow-up with multiple steps", steps: []MessageTriggerStep{shell, {Action: "agent", PSFollowUp: true}}, wantErr: "ps_follow_up requires"},
		{name: "follow-up with manual review", steps: []MessageTriggerStep{{Action: "agent", PSFollowUp: true}}, mode: "manual", wantErr: "ps_follow_up requires"},
		{name: "follow-up with prompt", steps: []MessageTriggerStep{{Action: "agent", Prompt: "prompt", PSFollowUp: true}}, wantErr: "ps_follow_up requires"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rule := messageTriggerStepsConfigRule()
			rule.Steps, rule.Action = tt.steps, tt.legacy
			if tt.mode != "" {
				rule.TriggerMode = tt.mode
			}
			_, err := NormalizeMessageTriggerRules([]MessageTriggerRule{rule}, []string{"feishu"}, MessageTriggerModel{})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("normalization error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
