package config

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestMessageTriggerConfigRoundTripsActionSteps(t *testing.T) {
	t.Setenv("CC_TRIGGER_TEST_COMMAND", "expanded by config")
	setupMessageTriggerConfig(t, messageTriggerConfigFixture)
	legacy, _ := getMessageTriggerRules(t, "alpha")
	if len(legacy) != 1 || legacy[0].Action != "agent" || legacy[0].Steps != nil {
		t.Fatalf("legacy action changed on read: %#v", legacy)
	}
	prefix, _, _ := strings.Cut(messageTriggerConfigFixture, "[[projects.message_triggers]]")
	_, suffix, _ := strings.Cut(messageTriggerConfigFixture, "# The next project")
	suffix = "# The next project" + suffix
	assertOtherConfigUnchanged := func() []byte {
		t.Helper()
		contents := readMessageTriggerConfig(t)
		if !bytes.HasPrefix(contents, []byte(prefix)) || !bytes.HasSuffix(contents, []byte(suffix)) {
			t.Fatal("saving action steps changed the surrounding configuration")
		}
		return contents
	}

	steps := []core.MessageTriggerStep{
		{Action: "shell", Command: "echo ${CC_TRIGGER_TEST_COMMAND}"},
		{Action: "agent", Prompt: "Summarize ${message}."},
		{Action: "shell", Command: "echo after"},
	}
	workflow := core.MessageTriggerRule{
		Name: "Workflow", Enabled: true, Platform: "lark", TriggerMode: "direct",
		Groups: triggerTestGroup(core.MessageTriggerCondition{Type: "regex", Value: "^start$"}),
		Steps:  slices.Clone(steps),
	}
	next := append(slices.Clone(legacy), workflow)
	saved, _, err := SaveProjectMessageTriggers("alpha", core.MessageTriggerRulesRevision(legacy), next)
	if err != nil {
		t.Fatal(err)
	}
	const stepHeader = "[[projects.message_triggers.steps]]"
	if count := bytes.Count(assertOtherConfigUnchanged(), []byte(stepHeader)); count != len(steps) {
		t.Fatalf("saved %d step tables, want %d", count, len(steps))
	}
	reloaded, _ := getMessageTriggerRules(t, "alpha")
	if len(reloaded) != 2 ||
		core.MessageTriggerRulesRevision(reloaded[:1]) != core.MessageTriggerRulesRevision(legacy) ||
		!slices.Equal(reloaded[1].Steps, steps) || reloaded[1].Action != "" {
		t.Fatalf("mixed legacy and multi-step rules did not round-trip: %#v", reloaded)
	}
	initialRevision := core.MessageTriggerRulesRevision(saved)
	if core.MessageTriggerRulesRevision(reloaded) != initialRevision {
		t.Fatal("saving and reloading disagreed about the configuration revision")
	}

	slices.Reverse(steps)
	reloaded[1].Steps = steps
	reordered, _, err := SaveProjectMessageTriggers("alpha", initialRevision, reloaded)
	if err != nil {
		t.Fatal(err)
	}
	reorderedRevision := core.MessageTriggerRulesRevision(reordered)
	if reorderedRevision == initialRevision {
		t.Fatal("reordering the steps did not change the revision")
	}
	contents := assertOtherConfigUnchanged()
	if count := bytes.Count(contents, []byte(stepHeader)); count != len(steps) {
		t.Fatalf("reordering left %d step tables, want %d", count, len(steps))
	}
	reloaded, _ = getMessageTriggerRules(t, "alpha")
	if !slices.Equal(reloaded[1].Steps, steps) {
		t.Fatalf("reloaded step ordering = %#v, want %#v", reloaded[1].Steps, steps)
	}

	if _, _, err := SaveProjectMessageTriggers("alpha", reorderedRevision, legacy); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(assertOtherConfigUnchanged(), []byte(stepHeader)) {
		t.Fatal("deleting the multi-step rule left step tables on disk")
	}
}

func TestMessageTriggerConfigRejectsEmptyActionSteps(t *testing.T) {
	fixture := strings.Replace(messageTriggerConfigFixture, `action = "agent"`, "steps = []", 1)
	setupMessageTriggerConfig(t, fixture)
	if _, _, err := GetProjectMessageTriggers("alpha"); err == nil || !strings.Contains(err.Error(), "at least one step") {
		t.Fatalf("read empty steps error = %v, want at least one step", err)
	}
}
