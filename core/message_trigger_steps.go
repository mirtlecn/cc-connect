package core

import (
	"log/slog"
	"strings"
	"sync"
)

// A step's completion follows its reply context through the normal Agent queue.
type messageTriggerAgentStep struct {
	rule            *MessageTriggerRule
	failureReply    *messageTriggerReply
	workDir         string
	workDirSource   interface{ GetWorkDir() string }
	done            chan MessageProcessingOutcome
	once            sync.Once
	managesFeedback bool
}

func (r *messageTriggerReply) hasAgentStep() bool {
	return r != nil && r.agentStep != nil
}

func (r *messageTriggerReply) completeAgentStep(outcome MessageProcessingOutcome) {
	if r.hasAgentStep() {
		r.agentStep.once.Do(func() { r.agentStep.done <- outcome })
	}
}

func (r *messageTriggerReply) managesProcessingFeedback() bool {
	return r.hasAgentStep() && r.agentStep.managesFeedback
}

func (r *messageTriggerReply) forFailure() *messageTriggerReply {
	if r.hasAgentStep() {
		return r.agentStep.failureReply
	}
	return r
}

func (e *Engine) messageTriggerExecutionStatus(p Platform, messageID string, rule *MessageTriggerRule) MessageProcessingOutcome {
	if e.ctx.Err() != nil || e.triggerSourceRecalled(p, messageID) {
		return MessageProcessingCancelled
	}
	if !e.isCurrentMessageTrigger(rule) {
		return MessageProcessingFailed
	}
	return MessageProcessingSucceeded
}

func (e *Engine) mayStartMessageTriggerAgentStep(p Platform, messageID string, reply *messageTriggerReply) bool {
	if !reply.hasAgentStep() {
		return true
	}
	outcome := e.messageTriggerExecutionStatus(p, messageID, reply.agentStep.rule)
	if outcome != MessageProcessingSucceeded {
		reply.completeAgentStep(outcome)
		return false
	}
	if source := reply.agentStep.workDirSource; source != nil {
		workDir := strings.TrimSpace(source.GetWorkDir())
		if workDir != "" && normalizeWorkspacePath(workDir) != reply.agentStep.workDir {
			e.replyToMessageTrigger(p, reply.forFailure(), e.i18n.T(MsgMessageTriggerWorkDirChanged), reply.agentStep.workDir)
			reply.completeAgentStep(MessageProcessingFailed)
			return false
		}
	}
	return true
}

func (e *Engine) startMessageTriggerSteps(p Platform, msg *Message, agent Agent, rule *MessageTriggerRule, steps []MessageTriggerStep, submitAgent func(*Message, string)) {
	admitted := *msg
	msg.processingFeedback = nil
	workDir := e.commandWorkDir(agent, msg)
	go e.runMessageTriggerSteps(p, admitted, agent, workDir, rule, steps, submitAgent)
}

func (e *Engine) runMessageTriggerSteps(p Platform, msg Message, agent Agent, workDir string, rule *MessageTriggerRule, steps []MessageTriggerStep, submitAgent func(*Message, string)) {
	outcome := MessageProcessingFailed
	receiptOwned := false
	if accepted := msg.OnAccepted; accepted != nil {
		msg.OnAccepted = func() {
			receiptOwned = true
			accepted()
		}
	}
	if finish := msg.processingFeedback; finish != nil {
		defer func() { finish(outcome, receiptOwned) }()
	}

	for i, step := range steps {
		outcome = e.messageTriggerExecutionStatus(p, msg.MessageID, rule)
		if outcome != MessageProcessingSucceeded {
			return
		}
		reply := &messageTriggerReply{source: msg.triggerReplyCtx.source}
		if i == len(steps)-1 {
			reply.ccUserIDs = msg.triggerReplyCtx.ccUserIDs
		}
		if step.Action == "shell" {
			outcome = e.runMessageTriggerShellStep(p, &msg, workDir, rule, step, reply)
		} else {
			outcome = e.runMessageTriggerAgentStep(p, &msg, agent, workDir, rule, step, reply, submitAgent)
		}
		if outcome != MessageProcessingSucceeded {
			return
		}
	}
}

func (e *Engine) runMessageTriggerShellStep(p Platform, msg *Message, workDir string, rule *MessageTriggerRule, step MessageTriggerStep, reply *messageTriggerReply) MessageProcessingOutcome {
	select {
	case e.messageTriggers.shells <- struct{}{}:
	case <-e.ctx.Done():
		return MessageProcessingCancelled
	default:
		slog.Warn("message trigger: shell concurrency limit", "project", e.name, "rule", rule.Name)
		e.replyToMessageTrigger(p, msg.triggerReplyCtx, e.i18n.T(MsgPreviousProcessing), workDir)
		return MessageProcessingFailed
	}
	defer func() { <-e.messageTriggers.shells }()
	runMessageAccepted(msg)
	if indicator, ok := p.(TypingIndicator); ok && msg.processingFeedback == nil {
		if stop := indicator.StartTyping(e.ctx, msg.ReplyCtx); stop != nil {
			defer stop()
		}
	}
	result, err := e.runMessageTriggerShell(step.Command, workDir, msg)
	if e.ctx.Err() != nil || e.triggerSourceRecalled(p, msg.MessageID) {
		return MessageProcessingCancelled
	}
	if err != nil {
		slog.Warn("message trigger: command failed", "project", e.name, "rule", rule.Name, "error", err)
		result = strings.TrimSpace(e.i18n.Tf(MsgError, err) + "\n" + result)
		e.replyToMessageTrigger(p, msg.triggerReplyCtx, result, workDir)
		return MessageProcessingFailed
	}
	if result == "" {
		result = e.i18n.T(MsgEmptyResponse)
	}
	e.replyToMessageTrigger(p, reply, result, workDir)
	return MessageProcessingSucceeded
}

func (e *Engine) runMessageTriggerAgentStep(p Platform, msg *Message, agent Agent, workDir string, rule *MessageTriggerRule, step MessageTriggerStep, reply *messageTriggerReply, submitAgent func(*Message, string)) MessageProcessingOutcome {
	prefix, err := messageTriggerAgentPrefix(step.Prompt, msg)
	if err != nil {
		e.replyToMessageTrigger(p, msg.triggerReplyCtx, e.i18n.Tf(MsgError, err), workDir)
		return MessageProcessingFailed
	}
	workDirSource, _ := agent.(interface{ GetWorkDir() string })
	reply.agentStep = &messageTriggerAgentStep{
		rule:            rule,
		failureReply:    msg.triggerReplyCtx,
		workDir:         workDir,
		workDirSource:   workDirSource,
		done:            make(chan MessageProcessingOutcome, 1),
		managesFeedback: msg.processingFeedback != nil,
	}
	admitted := *msg
	admitted.triggerReplyCtx = reply
	admitted.Content = prefix + admitted.Content
	submitAgent(&admitted, prefix)
	msg.OnAccepted = admitted.OnAccepted
	select {
	case outcome := <-reply.agentStep.done:
		return outcome
	case <-e.ctx.Done():
		return MessageProcessingCancelled
	}
}

func messageTriggerAgentPrefix(template string, msg *Message) (string, error) {
	if template == "" {
		return "", nil
	}
	prompt, err := expandMessageTriggerPrompt(template, msg.Trigger.Body, msg.triggerCaptures)
	if err != nil {
		return "", err
	}
	return prompt + "\n\n", nil
}
