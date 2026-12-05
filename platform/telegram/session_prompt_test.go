package telegram

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
	"github.com/go-telegram/bot/models"
)

func TestNewTelegramConversationCanDeliverRequestedFile(t *testing.T) {
	const request = "生成一个 Excel，把文件发回来"
	const attachmentName = "report.xlsx"
	const attachmentData = "workbook fixture"
	const chatID int64 = 123
	attachments := make(chan struct{}, 1)
	p := newTelegramTestPlatform(t, func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "sendChatAction":
			_, _ = fmt.Fprint(w, `{"ok":true,"result":true}`)
		case "sendMessage":
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":200}}`)
		case "sendDocument":
			file, header, err := r.FormFile("document")
			if err != nil {
				t.Error(err)
				http.Error(w, "missing attachment", http.StatusBadRequest)
				return
			}
			defer func() { _ = file.Close() }()
			data, err := io.ReadAll(file)
			if err != nil || string(data) != attachmentData ||
				header.Filename != attachmentName || r.FormValue("chat_id") != "123" {
				t.Errorf("wrong attachment delivery: name %q, bytes %q, chat %q, error %v",
					header.Filename, data, r.FormValue("chat_id"), err)
			}
			attachments <- struct{}{}
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"message_id":201}}`)
		default:
			t.Errorf("unexpected Bot API route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	p.httpClient = &http.Client{Transport: rejectTelegramRichTransport{}}
	p.allowFrom = "*"
	p.newTypingTicker = func(d time.Duration) typingTicker { return &stdlibTypingTicker{Ticker: time.NewTicker(d)} }
	agent := &telegramTriggerCUJAgent{prompts: make(chan string, 1), events: make(chan core.Event, 1)}
	engine := core.NewEngine("telegram-session-prompt", agent, []core.Platform{p}, "", core.LangChinese)
	t.Cleanup(func() {
		if err := engine.Stop(); err != nil {
			t.Error(err)
		}
	})
	engine.SetSkipGit(true)
	engine.SetDisplayConfig(core.DisplayCfg{Mode: "quiet"})
	engine.SetStreamPreviewCfg(core.StreamPreviewCfg{})
	p.handler = engine.ReceiveMessage
	p.processUpdate(context.Background(), &models.Update{Message: &models.Message{
		ID: 100, Date: int(time.Now().Unix()), Chat: models.Chat{ID: chatID, Type: models.ChatTypePrivate},
		From: &models.User{ID: chatID, Username: "alice"}, Text: request,
	}})
	select {
	case prompt := <-agent.prompts:
		if !strings.Contains(prompt, "telegram") || !strings.Contains(prompt, "附件") || !strings.HasSuffix(prompt, request) {
			t.Fatalf("first agent prompt lacks channel delivery guidance: %q", prompt)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Telegram message did not reach the agent")
	}
	if err := engine.SendToSessionWithAttachments(p.buildSessionKey(chatID, 0, chatID), "", nil,
		[]core.FileAttachment{{FileName: attachmentName, Data: []byte(attachmentData)}}, nil, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-attachments:
	default:
		t.Fatal("Telegram Bot API did not receive the attachment")
	}
}
