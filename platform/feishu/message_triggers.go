package feishu

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/cc-connect/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const triggerConfirmationPrefix = "trigger-confirm:"
const triggerConfirmationRouteKey = "trigger_route"
const processingReactionTimeout = 5 * time.Second
const failedProcessingEmoji = "CrossMark"

var triggerMentionPlaceholder = regexp.MustCompile(`@_user_[0-9]+`)

func (p *Platform) SetMessageTriggerGroups(groups []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messageTriggerGroups = slices.Clone(groups)
	p.messageTriggerAllGroups = false
}

func (p *Platform) SetMessageTriggerPrivateChats(enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messageTriggerPrivateChats = enabled
}

func (p *Platform) SetMessageTriggerScope(groups []string, allGroups, privateChats bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messageTriggerGroups = slices.Clone(groups)
	p.messageTriggerAllGroups = allGroups
	p.messageTriggerPrivateChats = privateChats
}

func (p *Platform) watchesTriggerChat(chatType, chatID string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	switch chatType {
	case "group":
		return chatID != "" && (p.messageTriggerAllGroups || slices.Contains(p.messageTriggerGroups, chatID))
	case "p2p":
		return p.messageTriggerPrivateChats
	default:
		return false
	}
}

func feishuTriggerIDs(id *larkim.UserId) []string {
	var ids []string
	if id == nil {
		return ids
	}
	for _, value := range []*string{id.OpenId, id.UserId, id.UnionId} {
		if s := stringValue(value); s != "" && !slices.Contains(ids, s) {
			ids = append(ids, s)
		}
	}
	return ids
}

func (p *Platform) triggerEvent(msg *larkim.EventMessage, senderID *larkim.UserId, senderType, botOpenID string) *core.MessageTriggerEvent {
	chatID := stringValue(msg.ChatId)
	chatType := stringValue(msg.ChatType)
	if !isGroupHistoryMessageType(stringValue(msg.MessageType)) ||
		!p.watchesTriggerChat(chatType, chatID) || senderType != "user" {
		return nil
	}
	senderIDs := feishuTriggerIDs(senderID)
	if len(senderIDs) == 0 {
		return nil
	}
	privateChat := chatType == "p2p"
	event := &core.MessageTriggerEvent{
		ChatID: chatID, PrivateChat: privateChat, SenderIDs: senderIDs, BotMentionKnown: privateChat || botOpenID != "",
		DirectBotMention: botOpenID != "" && isBotMentioned(msg.Mentions, botOpenID),
	}
	mentionKeys := make(map[string]struct{}, len(msg.Mentions))
	for _, mention := range msg.Mentions {
		if mention == nil || mention.Id == nil || stringValue(mention.Id.OpenId) == "" {
			event.BotMentionKnown = false
			continue
		}
		mentionKeys[stringValue(mention.Key)] = struct{}{}
		event.MentionedIDs = append(event.MentionedIDs, feishuTriggerIDs(mention.Id)...)
	}
	// Rich text can supply a native OpenID directly in an at element, or
	// refer to the event's mention list by placeholder.
	if stringValue(msg.MessageType) == "text" {
		var body struct{ Text string }
		if json.Unmarshal([]byte(stringValue(msg.Content)), &body) != nil {
			event.BotMentionKnown = false
		}
		for _, placeholder := range triggerMentionPlaceholder.FindAllString(body.Text, -1) {
			if _, resolved := mentionKeys[placeholder]; !resolved {
				event.BotMentionKnown = false
			}
		}
	} else {
		if post := p.parsePostBody(stringValue(msg.Content)); post != nil {
			for _, line := range post.Content {
				for _, elem := range line {
					if elem.Tag != "at" || elem.UserId == "all" {
						continue
					}
					if _, resolved := mentionKeys[elem.UserId]; resolved {
						continue
					}
					if strings.HasPrefix(elem.UserId, "ou_") && isValidFeishuLookupID(elem.UserId) {
						event.MentionedIDs = append(event.MentionedIDs, elem.UserId)
						event.DirectBotMention = event.DirectBotMention || elem.UserId == botOpenID
					} else {
						event.BotMentionKnown = false
					}
				}
			}
		} else {
			event.BotMentionKnown = false
		}
	}
	return event
}

func (p *Platform) TriggerReplyContext(msg *core.Message) (any, error) {
	rc, ok := msg.ReplyCtx.(replyContext)
	if !ok || msg.Trigger == nil || rc.chatID == "" || rc.chatID != msg.Trigger.ChatID ||
		rc.messageID == "" || rc.messageID != msg.MessageID || !strings.HasPrefix(msg.UserID, "ou_") ||
		!isValidFeishuLookupID(msg.UserID) {
		return nil, fmt.Errorf("%s: trigger reply requires the source message and sender OpenID", p.tag())
	}
	name := msg.UserName
	if name == "" {
		name = msg.UserID
	}
	rc.triggerSenderID = msg.UserID
	rc.triggerSenderName = name
	return rc, nil
}

func (p *Platform) replyToTrigger(ctx context.Context, rc replyContext, content string) error {
	msgType, body := buildReplyContent(rc.triggerResultText(content))
	return p.replyMessage(ctx, rc, msgType, body)
}

func (rc replyContext) triggerResultText(content string) string {
	mention := fmt.Sprintf(`<at user_id="%s">%s</at>`, rc.triggerSenderID, html.EscapeString(rc.triggerSenderName))
	if len(rc.triggerCCIDs) != 0 {
		content += "\n\ncc " + feishuTriggerMentions(rc.triggerCCIDs, `<at user_id="%s"></at>`)
	}
	return mention + "\n" + content
}

func (p *Platform) WithMessageTriggerCC(rctx any, userIDs []string) (any, error) {
	rc, ok := rctx.(replyContext)
	if !ok || rc.triggerSenderID == "" {
		return nil, fmt.Errorf("%s: cc requires the trigger reply context", p.tag())
	}
	rc.triggerCCIDs = feishuTriggerUserIDs(userIDs)
	if len(rc.triggerCCIDs) == 0 {
		return nil, fmt.Errorf("%s: cc requires a Feishu user OpenID", p.tag())
	}
	return rc, nil
}

func feishuTriggerUserIDs(userIDs []string) []string {
	seen := make(map[string]struct{}, len(userIDs))
	ids := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		id = strings.TrimSpace(id)
		if !strings.HasPrefix(id, "ou_") || len(id) <= len("ou_") || !isValidFeishuLookupID(id) {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	return ids
}

func feishuTriggerMentions(userIDs []string, format string) string {
	mentions := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		mentions = append(mentions, fmt.Sprintf(format, id))
	}
	return strings.Join(mentions, " ")
}

func withTriggerCardResult(ctx context.Context, cardJSON string) (string, error) {
	rc, ok := core.MessageTriggerResult(ctx).(replyContext)
	if !ok || rc.triggerSenderID == "" {
		return cardJSON, nil
	}
	var card map[string]any
	decoder := json.NewDecoder(strings.NewReader(cardJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&card); err != nil {
		return "", fmt.Errorf("feishu: decode trigger result card: %w", err)
	}
	body, ok := card["body"].(map[string]any)
	if !ok {
		return "", fmt.Errorf("feishu: trigger result card has no body")
	}
	elements, ok := body["elements"].([]any)
	if !ok {
		return "", fmt.Errorf("feishu: trigger result card body has no elements")
	}
	sender := map[string]any{"tag": "markdown", "content": fmt.Sprintf(`<at id=%s></at>`, rc.triggerSenderID)}
	elements = append([]any{sender}, elements...)
	if len(rc.triggerCCIDs) != 0 {
		mentions := feishuTriggerMentions(rc.triggerCCIDs, `<at id=%s></at>`)
		elements = append(elements, map[string]any{"tag": "markdown", "content": "cc " + mentions})
	}
	body["elements"] = elements
	encoded, err := json.Marshal(card)
	return string(encoded), err
}

func (p *Platform) StartMessageProcessingFeedback(ctx context.Context, rctx any) func(core.MessageProcessingOutcome, bool) {
	rc, ok := rctx.(replyContext)
	if !ok || rc.messageID == "" {
		return func(core.MessageProcessingOutcome, bool) {}
	}
	processingEmoji := p.reactionEmoji
	var reactionID string
	if processingEmoji != "" && !p.isMessageRecalled(rc.messageID) {
		requestCtx, cancel := context.WithTimeout(ctx, processingReactionTimeout)
		reactionID = p.addReactionWithEmojiContext(requestCtx, rc.messageID, processingEmoji)
		cancel()
	}

	finish := func(outcome core.MessageProcessingOutcome, receiptOwned bool) {
		receiptEmoji := ""
		if receiptOwned && rc.receiptMessageID == rc.messageID {
			receiptEmoji = rc.receiptEmoji
		}
		terminalEmoji := ""
		switch outcome {
		case core.MessageProcessingSucceeded:
			terminalEmoji = p.doneEmoji
		case core.MessageProcessingFailed:
			terminalEmoji = failedProcessingEmoji
		case core.MessageProcessingHandOff, core.MessageProcessingCancelled:
		}
		if terminalEmoji != "" && p.isMessageRecalled(rc.messageID) {
			terminalEmoji = ""
		}
		if reactionID != "" && processingEmoji != terminalEmoji && processingEmoji != receiptEmoji {
			requestCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), processingReactionTimeout)
			p.removeReactionWithContext(requestCtx, rc.messageID, reactionID)
			cancel()
		}
		if terminalEmoji != "" && terminalEmoji != receiptEmoji && (reactionID == "" || terminalEmoji != processingEmoji) {
			requestCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), processingReactionTimeout)
			defer cancel()
			p.addReactionWithEmojiContext(requestCtx, rc.messageID, terminalEmoji)
		}
	}

	var once sync.Once
	return func(outcome core.MessageProcessingOutcome, receiptOwned bool) {
		once.Do(func() {
			if outcome == core.MessageProcessingHandOff {
				finish(outcome, receiptOwned)
				return
			}
			go finish(outcome, receiptOwned)
		})
	}
}

func (p *Platform) SetMessageTriggerConfirmationHandler(handler func(id, chatID, userID string, approved bool) (feedback string, resolved bool)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.triggerConfirmationHandler = handler
}

func (p *Platform) SendMessageTriggerConfirmation(ctx context.Context, rctx any, id, prompt, yesLabel, noLabel string, adminIDs []string) error {
	rc, ok := rctx.(replyContext)
	if !ok || rc.messageID == "" {
		return fmt.Errorf("%s: trigger confirmation requires the source message", p.tag())
	}
	mentions := feishuTriggerMentions(feishuTriggerUserIDs(adminIDs), `<at id=%s></at>`)
	if mentions == "" {
		return fmt.Errorf("%s: trigger confirmation requires a Feishu administrator OpenID", p.tag())
	}
	// Several projects can share a single bot and a group. Include the
	// originating adapter's routing key so an unrelated project's expired
	// response cannot intercept the click before it reaches the owner.
	p.mu.Lock()
	if p.triggerConfirmationRoute == "" {
		p.triggerConfirmationRoute = rand.Text()
	}
	route := p.triggerConfirmationRoute
	p.mu.Unlock()
	yes := core.PrimaryBtn(yesLabel, triggerConfirmationPrefix+id+":y")
	no := core.DefaultBtn(noLabel, triggerConfirmationPrefix+id+":n")
	yes.Extra = map[string]string{triggerConfirmationRouteKey: route}
	no.Extra = yes.Extra
	card := core.NewCard().Markdown(html.EscapeString(prompt)+"\n\ncc "+mentions).Buttons(yes, no).Build()
	body, err := json.Marshal(renderCardMapWithSharedUpdates(card, "", true))
	if err != nil {
		return fmt.Errorf("%s: encode trigger confirmation card: %w", p.tag(), err)
	}
	return p.replyMessage(ctx, rc, larkim.MsgTypeInteractive, string(body))
}

func (p *Platform) onTriggerConfirmation(data, route, chatID, userID string) *callback.CardActionTriggerResponse {
	id, choice, ok := strings.Cut(data, ":")
	if !ok || id == "" || (choice != "y" && choice != "n") {
		return nil
	}
	p.mu.RLock()
	handler := p.triggerConfirmationHandler
	owned := route != "" && route == p.triggerConfirmationRoute
	p.mu.RUnlock()
	if !owned || handler == nil {
		return nil
	}
	feedback, resolved := handler(id, chatID, userID, choice == "y")
	response := &callback.CardActionTriggerResponse{
		Toast: &callback.Toast{Type: "info", Content: feedback},
	}
	if resolved {
		response.Card = &callback.Card{
			Type: "raw",
			Data: renderCardMapWithSharedUpdates(core.NewCard().Markdown(feedback).Build(), "", true),
		}
	}
	return response
}
