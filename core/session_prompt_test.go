package core

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type sessionPromptTestPlatform struct{ stubMediaPlatform }

func (*sessionPromptTestPlatform) FormattingInstructions() string {
	return "Use the channel's formatting."
}
func (*sessionPromptTestPlatform) SessionInstructions() string {
	return "This channel supports native charts."
}

type nativeFormattingTestAgent struct{ stubAgent }

func (*nativeFormattingTestAgent) SetPlatformPrompt(string) {}

func TestBuildPlatformSessionPrompt_RespectsCapabilitiesAndSettings(t *testing.T) {
	platform := &sessionPromptTestPlatform{stubMediaPlatform: stubMediaPlatform{stubPlatformEngine: stubPlatformEngine{n: "chat-instance"}}}
	plain := &stubPlatformEngine{n: "plain"}
	agent := &stubAgent{}
	engine := NewEngine("test", agent, []Platform{platform, plain}, "", LangEnglish)
	t.Cleanup(func() { _ = engine.Stop() })
	engine.SetPlatformSessionPromptAliases(map[string]string{"Chat-instance": "other"})
	input := map[string]string{"Other": "Custom conventions."}
	engine.SetPlatformSessionPrompts(input)
	delete(input, "Other")

	prompt := engine.buildPlatformSessionPrompt(platform, agent)
	for _, want := range []string{"on chat-instance.", "file attachments", "deliver images", "native charts", "Custom conventions."} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt misses %q: %q", want, prompt)
		}
	}
	if strings.Count(prompt, platform.FormattingInstructions()) != 1 {
		t.Errorf("expected one fallback formatting instruction: %q", prompt)
	}
	if native := engine.buildPlatformSessionPrompt(platform, &nativeFormattingTestAgent{}); strings.Contains(native, platform.FormattingInstructions()) {
		t.Errorf("native formatting was duplicated: %q", native)
	}
	if plainPrompt := engine.buildPlatformSessionPrompt(plain, agent); strings.Contains(plainPrompt, "can deliver") || strings.Contains(plainPrompt, "Custom conventions.") {
		t.Errorf("plain adapter promises unsupported capabilities or inherits another channel's prompt: %q", plainPrompt)
	}

	engine.SetAttachmentSendEnabled(false)
	if disabled := engine.buildPlatformSessionPrompt(platform, agent); !strings.Contains(disabled, "disabled by configuration") || strings.Contains(disabled, "can deliver") {
		t.Errorf("disabled attachment delivery appears enabled: %q", disabled)
	}
	custom := ""
	engine.UpdatePlatformSessionPrompts(map[string]*string{"other": &custom})
	if disabled := engine.buildPlatformSessionPrompt(platform, agent); disabled != "" {
		t.Errorf("disabled channel prompt = %q", disabled)
	}
	engine.UpdatePlatformSessionPrompts(map[string]*string{"other": nil})
	if restored := engine.buildPlatformSessionPrompt(platform, agent); restored == "" || strings.Contains(restored, "Custom conventions.") {
		t.Errorf("restored default is missing or still includes old instructions: %q", restored)
	}
}

type rejectingSessionPromptAgent struct {
	*cujAgentSession
	rejectedPrompt   string
	exitWhenRejected bool
}

func (s *rejectingSessionPromptAgent) Send(prompt, messageID string, images []ImageAttachment, files []FileAttachment) error {
	s.mu.Lock()
	if s.rejectedPrompt == "" {
		s.rejectedPrompt = prompt
		s.mu.Unlock()
		if s.exitWhenRejected {
			s.closed.Set(true)
		}
		return errors.New("turn rejected")
	}
	s.mu.Unlock()
	return s.cujAgentSession.Send(prompt, messageID, images, files)
}

func TestPlatformSessionPrompt_FirstSendRejected(t *testing.T) {
	platform := &stubPlatformEngine{n: "chat"}
	agentSession := &rejectingSessionPromptAgent{cujAgentSession: newCUJAgentSession()}
	agent := &resultAgent{session: agentSession}
	engine := NewEngine("test", agent, []Platform{platform}, "", LangEnglish)
	t.Cleanup(func() { _ = engine.Stop() })
	key := "chat:alice"
	for _, request := range []string{"first request", "retry request", "later request"} {
		engine.ReceiveMessage(platform, &Message{SessionKey: key, Platform: platform.Name(), ReplyCtx: "chat", Content: request})
		waitForSessionIdle(t, engine.sessions.GetOrCreateActive(key))
	}
	agentSession.mu.Lock()
	rejected := agentSession.rejectedPrompt
	agentSession.mu.Unlock()
	accepted := agentSession.getSentPrompts()
	const prefix = "You are speaking with the user through CC-Connect on chat."
	if !strings.HasPrefix(rejected, prefix) || len(accepted) != 2 || !strings.HasPrefix(accepted[0], prefix) || accepted[1] != "later request" {
		t.Fatalf("rejected = %q, accepted = %q, want the first two attempts prefixed", rejected, accepted)
	}
}

func TestPlatformSessionPrompt_RejectedFirstSendResumesWithGuidance(t *testing.T) {
	platform := &stubPlatformEngine{n: "chat"}
	dead := &rejectingSessionPromptAgent{cujAgentSession: newCUJAgentSession(), exitWhenRejected: true}
	resumed := newCUJAgentSession()
	starts := make(chan string, 2)
	agent := &controllableAgent{startSessionFn: func(_ context.Context, id string) (AgentSession, error) {
		starts <- id
		if id == "" {
			return dead, nil
		}
		return resumed, nil
	}}
	engine := NewEngine("test", agent, []Platform{platform}, "", LangEnglish)
	t.Cleanup(func() { _ = engine.Stop() })
	key := "chat:alice"
	for _, request := range []string{"first request", "retry request"} {
		engine.ReceiveMessage(platform, &Message{SessionKey: key, Platform: platform.Name(), ReplyCtx: "chat", Content: request})
		waitForSessionIdle(t, engine.sessions.GetOrCreateActive(key))
	}
	if len(starts) != 2 || <-starts != "" || <-starts != dead.CurrentSessionID() {
		t.Fatal("expected the second process to resume the empty, previously rejected conversation")
	}
	accepted := resumed.getSentPrompts()
	if len(accepted) != 1 || !strings.Contains(accepted[0], "through CC-Connect on chat.") {
		t.Fatalf("resumed conversation dropped its pending first-turn guidance: %q", accepted)
	}
}

func TestPlatformSessionPrompt_SkipsResumedAndScheduledTurns(t *testing.T) {
	for _, scenario := range []string{"resume", "heartbeat"} {
		t.Run(scenario, func(t *testing.T) {
			platform := &cujReplyCtxPlatform{stubPlatformEngine: &stubPlatformEngine{n: "chat"}}
			agentSession := newCUJAgentSession()
			agent := &resultAgent{session: agentSession}
			engine := NewEngine("test", agent, []Platform{platform}, "", LangEnglish)
			t.Cleanup(func() { _ = engine.Stop() })
			key := "chat:alice"
			session := engine.sessions.GetOrCreateActive(key)
			if scenario == "resume" {
				session.SetAgentSessionID(agentSession.CurrentSessionID(), agent.Name())
			} else if err := engine.ExecuteHeartbeat(key, "scheduled request", true); err != nil {
				t.Fatal(err)
			}
			engine.ReceiveMessage(platform, &Message{SessionKey: key, Platform: platform.Name(), ReplyCtx: "chat", Content: "user request"})
			waitForSessionIdle(t, session)
			prompts := agentSession.getSentPrompts()
			if strings.Contains(strings.Join(prompts, "\n"), "through CC-Connect") || len(prompts) == 0 || prompts[len(prompts)-1] != "user request" {
				t.Fatalf("unexpected prompts: %q", prompts)
			}
		})
	}
}
