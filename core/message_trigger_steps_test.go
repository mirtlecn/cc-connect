package core

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type triggerStepsTestSession struct {
	stubAgentSession
	events chan Event
	sent   chan string
}

func (s *triggerStepsTestSession) Events() <-chan Event { return s.events }

func (s *triggerStepsTestSession) Send(prompt, _ string, _ []ImageAttachment, _ []FileAttachment) error {
	s.sent <- prompt
	return nil
}

func (s *triggerStepsTestSession) ActiveTurnID() string { return "active-test-turn" }

func (s *triggerStepsTestSession) SteerActiveTurn(_, prompt, _ string, _ []ImageAttachment, _ []FileAttachment) (bool, error) {
	s.sent <- "steered: " + prompt
	return true, nil
}

type triggerStepsTestAgent struct {
	resultAgent
	workDir atomic.Value
}

func (a *triggerStepsTestAgent) GetWorkDir() string { return a.workDir.Load().(string) }

type triggerStepsTestFeedback struct {
	outcome MessageProcessingOutcome
	receipt bool
}

type triggerStepsTestPlatform struct {
	*messageTriggerTestPlatform
	feedback chan triggerStepsTestFeedback
}

func (p *triggerStepsTestPlatform) StartMessageProcessingFeedback(context.Context, any) func(MessageProcessingOutcome, bool) {
	return func(outcome MessageProcessingOutcome, receipt bool) {
		p.feedback <- triggerStepsTestFeedback{outcome: outcome, receipt: receipt}
	}
}

type triggerStepsTestEnv struct {
	*cujEnv
	platform *triggerStepsTestPlatform
	session  *triggerStepsTestSession
	agent    *triggerStepsTestAgent
	workDir  string
}

func newTriggerStepsTestEnv(t *testing.T, mode string, steps ...MessageTriggerStep) *triggerStepsTestEnv {
	t.Helper()
	p := &triggerStepsTestPlatform{messageTriggerTestPlatform: newMessageTriggerTestPlatform(), feedback: make(chan triggerStepsTestFeedback, 4)}
	session := &triggerStepsTestSession{events: make(chan Event, 8), sent: make(chan string, 8)}
	workDir := t.TempDir()
	a := &triggerStepsTestAgent{resultAgent: resultAgent{session: session}}
	a.workDir.Store(workDir)
	e := NewEngine("trigger-steps-test", a, []Platform{p}, filepath.Join(t.TempDir(), "sessions.json"), LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	e.SetReplyFooterEnabled(false)
	e.SetAdminFrom("admin")
	e.SetBusyMessageMode("steer")
	if runtime.GOOS == "windows" {
		e.SetShell("powershell.exe", "-Command", "")
	} else {
		e.SetShell("sh", "-c", "")
	}
	e.SetMessageTriggers([]MessageTriggerRule{{
		Name: "ordered", Enabled: true, Platform: p.Name(), TriggerMode: mode, Steps: steps,
		Groups:    []MessageTriggerGroup{{Conditions: []MessageTriggerCondition{{Type: "regex", Value: "^run sequence (.+)$"}}}},
		CCEnabled: true, CCUserIDs: []string{"observer"},
	}}, MessageTriggerModel{})
	return &triggerStepsTestEnv{cujEnv: &cujEnv{t: t, plat: p.stubPlatformEngine, engine: e}, platform: p, session: session, agent: a, workDir: workDir}
}

func triggerStepShell(posix, powershell string) MessageTriggerStep {
	if runtime.GOOS == "windows" {
		return MessageTriggerStep{Action: "shell", Command: powershell}
	}
	return MessageTriggerStep{Action: "shell", Command: posix}
}

func (env *triggerStepsTestEnv) trigger(id string) {
	env.engine.ReceiveMessage(env.platform, messageTriggerTestMessage(env.platform, id, "run sequence sample", false))
}

func (env *triggerStepsTestEnv) sendOrdinary(id, text string) {
	env.engine.ReceiveMessage(env.platform, &Message{Platform: env.platform.Name(), MessageID: id, SessionKey: "same-group-session",
		UserID: "sender", ReplyCtx: id, Content: text})
}

func (env *triggerStepsTestEnv) awaitPrompt(want string) {
	env.t.Helper()
	select {
	case prompt := <-env.session.sent:
		if !strings.Contains(prompt, want) || strings.HasPrefix(prompt, "steered:") {
			env.t.Fatalf("got Agent prompt %q, want %q", prompt, want)
		}
	case <-time.After(5 * time.Second):
		env.t.Fatalf("Agent did not receive %q", want)
	}
}

func (env *triggerStepsTestEnv) awaitOutcome(want MessageProcessingOutcome, receipt bool) {
	env.t.Helper()
	select {
	case got := <-env.platform.feedback:
		if got != (triggerStepsTestFeedback{outcome: want, receipt: receipt}) {
			env.t.Fatalf("got processing feedback %+v, want outcome %v and receipt %v", got, want, receipt)
		}
	case <-time.After(5 * time.Second):
		env.t.Fatalf("no processing feedback for outcome %v", want)
	}
}

func TestMessageTriggerStepsStopAfterShellFailure(t *testing.T) {
	env := newTriggerStepsTestEnv(t, "direct",
		triggerStepShell("printf 'failed shell'; exit 7", "Write-Output 'failed shell'; exit 7"),
		MessageTriggerStep{Action: "agent"},
		triggerStepShell("printf 'skipped shell'", "Write-Output 'skipped shell'"),
	)
	env.trigger("failure")
	env.awaitOutcome(MessageProcessingFailed, false)
	if !env.sentContains("source:failure cc observer ->") || !env.sentContains("failed shell") || env.sentContains("skipped shell") {
		t.Fatalf("unexpected failure output: %q", env.plat.getSent())
	}
	select {
	case got := <-env.session.sent:
		t.Fatalf("Agent started after failed shell: %q", got)
	default:
	}
}

func TestMessageTriggerStepsRunMultipleShellsWithoutAgent(t *testing.T) {
	env := newTriggerStepsTestEnv(t, "direct",
		triggerStepShell("printf 'ready' > sequence-marker; printf 'first shell'", "Set-Content -LiteralPath sequence-marker -Value ready; Write-Output 'first shell'"),
		triggerStepShell("test -f sequence-marker && printf 'second shell'", "if (-not (Test-Path -LiteralPath sequence-marker)) { exit 7 }; Write-Output 'second shell'"),
	)
	env.trigger("shell-only")
	env.awaitOutcome(MessageProcessingSucceeded, false)
	got := strings.Join(env.plat.getSent(), "\n")
	want := "source:shell-only -> first shell\nsource:shell-only cc observer -> second shell"
	if got != want {
		t.Fatalf("Shell outputs = %q, want %q", got, want)
	}
}

func TestMessageTriggerStepsDoNotContinueAfterAgentFailure(t *testing.T) {
	for _, event := range []Event{
		{Type: EventError, Error: errors.New("agent failed")},
		{Type: EventResult, Done: true, Content: "agent failed", Error: errors.New("failed terminal result")},
	} {
		t.Run(string(event.Type), func(t *testing.T) {
			env := newTriggerStepsTestEnv(t, "direct", MessageTriggerStep{Action: "agent"},
				triggerStepShell("printf 'skipped shell'", "Write-Output 'skipped shell'"))
			env.trigger("agent-failure")
			env.awaitPrompt("run sequence sample")
			env.session.events <- event
			env.awaitOutcome(MessageProcessingFailed, false)
			if !env.sentContains("source:agent-failure cc observer ->") || !env.sentContains("agent failed") || env.sentContains("skipped shell") {
				t.Fatalf("unexpected Agent failure output: %q", env.plat.getSent())
			}
		})
	}
}

func TestMessageTriggerStepsStopIfAgentWorkDirChangesWhileQueued(t *testing.T) {
	env := newTriggerStepsTestEnv(t, "direct", MessageTriggerStep{Action: "agent"},
		triggerStepShell("printf 'skipped shell'", "Write-Output 'skipped shell'"))
	env.sendOrdinary("busy", "previous turn")
	env.awaitPrompt("previous turn")
	env.trigger("queued")
	env.waitFor("queued trigger", 5*time.Second, func() bool {
		return env.sentContains(env.engine.i18n.T(MsgMessageQueued))
	})
	env.agent.workDir.Store(t.TempDir())
	env.session.events <- Event{Type: EventResult, Content: "previous answer", Done: true}
	env.awaitOutcome(MessageProcessingFailed, false)
	if !env.sentContains(env.engine.i18n.T(MsgMessageTriggerWorkDirChanged)) || env.sentContains("skipped shell") {
		t.Fatalf("unexpected workspace change output: %q", env.plat.getSent())
	}
	select {
	case got := <-env.session.sent:
		t.Fatalf("Agent started after the working directory changed: %q", got)
	default:
	}
}

func TestMessageTriggerStepsDiscardRecalledQueuedAgent(t *testing.T) {
	env := newTriggerStepsTestEnv(t, "direct", MessageTriggerStep{Action: "agent"},
		triggerStepShell("printf 'skipped shell'", "Write-Output 'skipped shell'"))
	env.engine.SetBusyMessageMode("queue")
	env.sendOrdinary("busy", "busy first turn")
	env.awaitPrompt("busy first turn")
	env.trigger("queued")
	env.waitFor("queued trigger", 5*time.Second, func() bool {
		return env.sentContains(env.engine.i18n.T(MsgMessageQueued))
	})
	env.engine.ReceiveMessage(env.platform, &Message{MessageID: "queued", Recalled: true})
	env.awaitOutcome(MessageProcessingCancelled, false)
	env.session.events <- Event{Type: EventResult, Content: "busy done", Done: true}
	env.sendOrdinary("next", "next turn")
	env.awaitPrompt("next turn")
	env.session.events <- Event{Type: EventResult, Content: "next done", Done: true}
	waitForSessionIdle(t, env.engine.sessions.GetOrCreateActive("same-group-session"))
	if env.sentContains("skipped shell") {
		t.Fatalf("Shell ran for a recalled sequence: %q", env.plat.getSent())
	}
}

func TestMessageTriggerStepsStopAfterAgentCancellation(t *testing.T) {
	env := newTriggerStepsTestEnv(t, "direct", MessageTriggerStep{Action: "agent"},
		triggerStepShell("printf 'skipped shell'", "Write-Output 'skipped shell'"))
	env.trigger("cancelled")
	env.awaitPrompt("run sequence sample")
	env.sendOrdinary("stop", "/stop")
	env.awaitOutcome(MessageProcessingCancelled, false)
	if env.sentContains("skipped shell") {
		t.Fatalf("Shell ran after /stop: %q", env.plat.getSent())
	}
}
