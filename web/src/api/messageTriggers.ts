import api from './client';

export type MessageTriggerMatch = 'and' | 'or';
export type MessageTriggerMode = 'direct' | 'manual' | 'intent';
export type MessageTriggerChatScope = 'group' | 'private' | 'all';

export type MessageTriggerCondition =
  | { type: 'group' | 'sender' | 'mentioned'; values: string[] }
  | { type: 'chat_scope'; value: MessageTriggerChatScope; values?: string[] }
  | { type: 'regex'; value: string }
  | { type: 'time_range'; start: string; end: string };

export interface MessageTriggerGroup {
  match: MessageTriggerMatch;
  conditions: MessageTriggerCondition[];
}

export type MessageTriggerStep =
  | { action: 'agent'; prompt?: string; ps_follow_up?: boolean }
  | { action: 'shell'; command: string };

interface MessageTriggerRuleFields {
  name: string;
  enabled: boolean;
  platform: string;
  group_match: MessageTriggerMatch;
  groups: MessageTriggerGroup[];
  trigger_mode: MessageTriggerMode;
  intent_prompt?: string;
  cc_enabled?: boolean;
  cc_user_ids?: string[];
}

export type MessageTriggerRule = MessageTriggerRuleFields & (
  | { steps: MessageTriggerStep[]; action?: never; prompt?: never; command?: never; ps_follow_up?: never }
  | { steps?: never; action: MessageTriggerStep['action']; prompt?: string; command?: string; ps_follow_up?: boolean }
);

export function getMessageTriggerSteps(rule: MessageTriggerRule): MessageTriggerStep[] {
  if (rule.steps !== undefined) return rule.steps;
  if (rule.action === 'shell') return [{ action: 'shell', command: rule.command ?? '' }];
  return [{ action: 'agent', prompt: rule.prompt, ps_follow_up: rule.ps_follow_up }];
}

export interface MessageTriggerSettings {
  rules: MessageTriggerRule[] | null;
  semantic_configured: boolean;
  revision: string;
}

export interface MessageTriggerModelSettings {
  api_type: 'responses' | 'chat_completions' | 'gemini';
  base_url: string;
  model: string;
  timeout_seconds?: number;
  api_key: string;
  send_images?: boolean;
}

const triggerPath = (project: string) => `/projects/${encodeURIComponent(project)}/message-triggers`;

export const getMessageTriggers = (project: string) =>
  api.get<MessageTriggerSettings>(triggerPath(project));

export const saveMessageTriggers = (project: string, rules: MessageTriggerRule[], revision: string) =>
  api.put<MessageTriggerSettings>(triggerPath(project), { rules, revision });

export const getMessageTriggerModel = () => api.get<MessageTriggerModelSettings>('/message-trigger-model');

export const saveMessageTriggerModel = (settings: MessageTriggerModelSettings) =>
  api.put<MessageTriggerModelSettings>('/message-trigger-model', settings);
