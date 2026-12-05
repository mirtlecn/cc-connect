import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { createInstance } from 'i18next';
import { createElement as h } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { I18nextProvider } from 'react-i18next';
import { createServer } from 'vite';

const webRoot = fileURLToPath(new URL('../../../', import.meta.url));
const i18n = createInstance();
const platforms = [
  { type: 'feishu' },
  { type: 'telegram', session_prompt: '' },
  { type: 'slack', session_prompt: 'Keep threads organized.\nUse concise replies.' },
  { type: 'discord', session_prompt: 'Keep existing instructions.' },
];
let server, ProjectSessionPrompts, sessionPromptChanges, updateProject;

before(async () => {
  const translation = JSON.parse(readFileSync(new URL('../../i18n/locales/en.json', import.meta.url), 'utf8'));
  await i18n.init({ lng: 'en', showSupportNotice: false, resources: { en: { translation } } });
  server = await createServer({
    root: webRoot,
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
    optimizeDeps: { noDiscovery: true, include: [] },
    appType: 'custom',
    logLevel: 'silent',
  });
  ({ default: ProjectSessionPrompts, sessionPromptChanges } = await server.ssrLoadModule('/src/pages/Projects/ProjectSessionPrompts.tsx'));
  ({ updateProject } = await server.ssrLoadModule('/src/api/projects.ts'));
});

after(async () => { await server?.close(); });

test('the saved values render with all three modes and an accessible editor', () => {
  const html = renderToStaticMarkup(h(I18nextProvider, { i18n }, h(ProjectSessionPrompts, {
    projectName: 'demo', platforms: platforms.slice(0, 3), onSaved() {},
  })));
  const selects = [...html.matchAll(/<select\b[^>]*>(.*?)<\/select>/g)];
  assert.deepEqual(selects.map(([, options]) => options.match(/value="([^"]+)" selected=""/)?.[1]), ['default', 'disabled', 'append']);
  const editor = html.match(/<textarea\b[^>]*id="([^"]+)"[^>]*>([\s\S]*?)<\/textarea>/);
  assert.ok(editor);
  assert.equal(editor[2], platforms[2].session_prompt);
  assert.ok(html.includes(`for="${editor[1]}"`));
  assert.match(html, /first request in a new session/);
  assert.match(html, /<button\b[^>]*disabled=""[^>]*>Save channel prompts<\/button>/);
});

test('the patch writes only changes and preserves all three stored modes', async t => {
  const custom = '  Send finished files to this chat.\nKeep existing filenames.  ';
  const patch = sessionPromptChanges(platforms, {
    feishu: { mode: 'append', text: custom },
    telegram: { mode: 'default', text: '' },
    slack: { mode: 'disabled', text: platforms[2].session_prompt },
    discord: { mode: 'append', text: platforms[3].session_prompt },
  });
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url, request) => {
    assert.equal(url, '/api/v1/projects/demo');
    assert.equal(request.method, 'PATCH');
    assert.deepEqual(JSON.parse(request.body), { platform_session_prompts: { feishu: custom, telegram: null, slack: '' } });
    return Response.json({ ok: true, data: { message: 'settings updated' } });
  });
  await updateProject('demo', { platform_session_prompts: patch });
  assert.equal(fetchMock.mock.callCount(), 1);
});

test('an empty append draft cannot disable the default by accident', () => {
  assert.equal(sessionPromptChanges(platforms, { feishu: { mode: 'append', text: ' \n\t' } }), null);
  assert.deepEqual(sessionPromptChanges(platforms, { feishu: { mode: 'default', text: '' } }), {});
});

test('duplicate channel types show one read-only entry and are omitted from the patch', () => {
  const repeated = [{ type: 'telegram' }, { type: '  Telegram ' }, { type: 'slack' }];
  const html = renderToStaticMarkup(h(I18nextProvider, { i18n }, h(ProjectSessionPrompts, {
    projectName: 'demo', platforms: repeated, onSaved() {},
  })));
  assert.equal([...html.matchAll(/>Telegram<\/legend>/g)].length, 1);
  assert.equal([...html.matchAll(/<select\b/g)].length, 1);
  assert.match(html, /Multiple channels of this type in the project use the default prompt/);
  assert.deepEqual(sessionPromptChanges(repeated, {
    telegram: { mode: 'disabled', text: '' },
    slack: { mode: 'append', text: 'Keep filenames.' },
  }), { slack: 'Keep filenames.' });
});
