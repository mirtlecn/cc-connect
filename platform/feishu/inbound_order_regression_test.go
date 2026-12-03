package feishu

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestFeishuInboundOrder_RichPostBeforeLaterPrivateText(t *testing.T) {
	testFeishuInboundOrderRichPost(t, inboundOrderTestOptions{})
}

func TestFeishuInboundOrder_WebhookRequestCancellationDoesNotDropQueuedMessages(t *testing.T) {
	testFeishuInboundOrderRichPost(t, inboundOrderTestOptions{requestScopedContext: true})
}

func TestFeishuInboundOrder_RecallUnblocksLaterPrivateText(t *testing.T) {
	testFeishuInboundOrderRichPost(t, inboundOrderTestOptions{recallPost: true})
}

type inboundOrderTestOptions struct {
	requestScopedContext bool
	recallPost           bool
}

func testFeishuInboundOrderRichPost(t *testing.T, options inboundOrderTestOptions) {
	t.Helper()
	const postID, textID, otherID = "om_rich_post", "om_later_text", "om_other_chat"
	image := []byte("\x89PNG\r\n\x1a\nexample")
	downloadStarted := make(chan struct{})
	releaseDownload := make(chan struct{})
	var startedOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseDownload) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/open-apis/im/v1/messages/om_rich_post/resources/img_example" ||
			r.URL.Query().Get("type") != "image" {
			t.Errorf("unexpected Feishu request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		startedOnce.Do(func() { close(downloadStarted) })
		select {
		case <-releaseDownload:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(image)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		release()
		server.Close()
	})

	messages := make(chan *core.Message, 3)
	recalls := make(chan *core.Message, 1)
	p := newGroupReplyAllTestPlatform(t, "feishu", nil, func(_ core.Platform, msg *core.Message) {
		if msg.Recalled {
			recalls <- msg
			return
		}
		messages <- msg
	})
	p.domain = server.URL
	p.resourceDownloadHTTP = server.Client()
	p.fetchResourceToken = func(context.Context) (string, error) { return "test-token", nil }
	p.SetMessageTriggerPrivateChats(true)
	p.inboundCoalesceWindow = time.Hour
	if options.requestScopedContext {
		p.encryptKey = "test-webhook"
	}
	t.Cleanup(p.flushInboundCoalesced)

	send := func(id, kind, body, chat, user string, timestamp int64) {
		t.Helper()
		event := makeGroupHistoryEvent(t, id, user, kind, body, chat, "", false)
		event.Event.Message.ChatType = stringPtr("p2p")
		event.Event.Message.CreateTime = stringPtr(strconv.FormatInt(timestamp, 10))
		ctx := context.Background()
		if options.requestScopedContext {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			// The webhook request context ends once its response has been sent.
			defer cancel()
		}
		if err := p.onMessage(ctx, event); err != nil {
			t.Fatalf("onMessage(%s): %v", id, err)
		}
	}
	check := func(msg *core.Message, id, body, chat, user string, timestamp int64) {
		t.Helper()
		if msg.MessageID != id || msg.Content != body || msg.UserMessageTimeMs != timestamp ||
			msg.SessionKey != "feishu:"+chat+":"+user {
			t.Fatalf("delivery = %s %q in %s at %d, want %s %q in %s at %d",
				msg.MessageID, msg.Content, msg.SessionKey, msg.UserMessageTimeMs, id, body, chat, timestamp)
		}
		if reply, ok := msg.ReplyCtx.(replyContext); !ok || reply.messageID != id || reply.chatID != chat {
			t.Fatalf("reply context for %s = %#v", id, msg.ReplyCtx)
		}
		if event := msg.Trigger; event == nil || event.ChatID != chat || event.Body != body ||
			!event.PrivateChat || !event.BotMentionKnown || event.RuleOnly || !slices.Equal(event.SenderIDs, []string{user}) {
			t.Fatalf("trigger for %s = %+v", id, event)
		}
	}

	postTime := time.Now().UnixMilli()
	send(postID, "post", `{"content":[[{"tag":"text","text":"带图正文"},{"tag":"img","image_key":"img_example"}]]}`,
		"oc_allowed", "ou_alice", postTime)
	select {
	case <-downloadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("image download did not start")
	}
	send(textID, "text", `{"text":"缺陷"}`, "oc_allowed", "ou_alice", postTime+1)
	send(otherID, "text", `{"text":"另一会话"}`, "oc_main", "ou_other", postTime+2)
	check(awaitGroupHistoryMessage(t, messages), otherID, "另一会话", "oc_main", "ou_other", postTime+2)
	assertNoGroupHistoryMessage(t, messages)

	if options.recallPost {
		event := &larkim.P2MessageRecalledV1{Event: &larkim.P2MessageRecalledV1Data{
			MessageId: stringPtr(postID), ChatId: stringPtr("oc_allowed"),
		}}
		if err := p.onMessageRecalled(context.Background(), event); err != nil {
			t.Fatalf("onMessageRecalled(%s): %v", postID, err)
		}
		if msg := awaitGroupHistoryMessage(t, recalls); msg.MessageID != postID {
			t.Fatalf("recall was reported for %s, want %s", msg.MessageID, postID)
		}
		// Keep the response blocked. The later text must proceed without it.
	} else {
		release()
		post := awaitGroupHistoryMessage(t, messages)
		check(post, postID, "带图正文", "oc_allowed", "ou_alice", postTime)
		if len(post.Images) != 1 || post.Images[0].MimeType != "image/png" || !bytes.Equal(post.Images[0].Data, image) {
			t.Fatalf("post lost its image: %#v", post.Images)
		}
	}
	text := awaitGroupHistoryMessage(t, messages)
	check(text, textID, "缺陷", "oc_allowed", "ou_alice", postTime+1)
	if len(text.Images) != 0 {
		t.Fatalf("later text inherited post images: %#v", text.Images)
	}
	if options.recallPost {
		assertNoGroupHistoryMessage(t, messages)
	}
}
