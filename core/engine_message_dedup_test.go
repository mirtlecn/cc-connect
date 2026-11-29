package core

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestEngineMessageIDDedupDropsRetransmission(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDedupConfig(true, time.Minute)
	msg := &Message{Platform: "test", SessionKey: "test:user", UserID: "user", MessageID: "delivery-1", Content: "/help", ReplyCtx: "ctx"}
	e.handleMessage(p, msg)
	first := len(p.getSent())
	if first == 0 {
		t.Fatal("first delivery produced no reply")
	}
	e.handleMessage(p, msg)
	if got := len(p.getSent()); got != first {
		t.Fatalf("retransmission produced %d replies; want %d", got, first)
	}
}

func TestEngineMessageIDDedupScopedToSession(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDedupConfig(true, time.Minute)
	for _, session := range []string{"test:user-a", "test:user-b"} {
		e.handleMessage(p, &Message{Platform: "test", SessionKey: session, UserID: session, MessageID: "same-id", Content: "/help", ReplyCtx: "ctx"})
	}
	if got := len(p.getSent()); got != 2 {
		t.Fatalf("different sessions produced %d replies; want 2", got)
	}
}

func TestEngineMessageIDDedupCanDisable(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDedupConfig(false, time.Minute)
	msg := &Message{Platform: "test", SessionKey: "test:user", UserID: "user", MessageID: "delivery-1", Content: "/help", ReplyCtx: "ctx"}
	e.handleMessage(p, msg)
	e.handleMessage(p, msg)
	if got := len(p.getSent()); got != 2 {
		t.Fatalf("disabled dedup produced %d replies; want 2", got)
	}
}

func TestEngineMessageIDDedupSkipsEmptyID(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDedupConfig(true, time.Minute)
	msg := &Message{Platform: "test", SessionKey: "test:user", UserID: "user", Content: "/help", ReplyCtx: "ctx"}
	e.handleMessage(p, msg)
	e.handleMessage(p, msg)
	if got := len(p.getSent()); got != 2 {
		t.Fatalf("empty ID produced %d replies; want 2", got)
	}
}

type dedupTestSTT struct {
	calls int
}

func (s *dedupTestSTT) Transcribe(context.Context, []byte, string, string) (string, error) {
	s.calls++
	return "/help", nil
}

func TestEngineMessageIDDedupPreservesVoiceTranscript(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDedupConfig(true, time.Minute)
	stt := &dedupTestSTT{}
	e.SetSpeechConfig(SpeechCfg{Enabled: true, STT: stt})
	for range 2 {
		e.ReceiveMessage(p, &Message{
			Platform: "test", SessionKey: "test:user", UserID: "user", MessageID: "voice",
			Audio: &AudioAttachment{Format: "mp3"}, ReplyCtx: "ctx",
		})
	}
	want := []string{
		e.i18n.T(MsgVoiceTranscribing),
		e.i18n.Tf(MsgVoiceTranscribed, "/help"),
	}
	if stt.calls != 1 {
		t.Fatalf("transcriptions = %d, want 1", stt.calls)
	}
	if got := p.getSent(); len(got) != 3 || !reflect.DeepEqual(got[:2], want) {
		t.Fatalf("replies = %v, want two transcription notices and a help reply", got)
	}
}
