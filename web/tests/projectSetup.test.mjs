import assert from 'node:assert/strict';
import test from 'node:test';
import { projectNameForDirectory, botChatUrl, pairingTask, pendingFeishuCLICommands } from '../src/pages/Projects/projectSetup.ts';

test('a project only needs an absolute directory, including on Windows', () => {
  assert.equal(projectNameForDirectory('/work/checkout-web/', []), 'checkout-web');
  assert.equal(projectNameForDirectory('D:\\work\\Shop Demo', []), 'Shop-Demo');
  assert.equal(projectNameForDirectory('\\\\server\\share\\client', []), 'client');
  assert.equal(projectNameForDirectory('/work/示例', []), 'my-project');
  for (const path of ['', 'relative', '../other', 'D:relative', '/']) {
    assert.equal(projectNameForDirectory(path, []), '');
  }
});

test('a directory name never silently reuses a listed project', () => {
  const names = ['shop', 'shop-2', 'my-project'];
  assert.equal(projectNameForDirectory('/work/shop', names), 'shop-3');
  assert.equal(projectNameForDirectory('/work/示例', names), 'my-project-2');
});

test('a bot shortcut can only open an official Feishu or Lark chat for this bot', () => {
  for (const domain of ['feishu.cn', 'larksuite.com']) {
    const url = 'https://applink.' + domain + '/client/bot/open?appId=cli_9a83';
    assert.equal(botChatUrl(url, 'cli_9a83'), url);
    assert.equal(botChatUrl(url), url);
    assert.equal(botChatUrl(url, 'cli_other'), undefined);
    for (const invalid of [
      url.replace('https:', 'http:'), url.replace(domain, domain + '.invalid'),
      url.replace(domain, domain + '@invalid.test'), url.replace('/bot/', '/other/'),
      url + '&pairing_code=private', url + '&appId=cli_other', url + '#private',
      url.replace('cli_9a83', ''), 'javascript:alert(1)', undefined,
    ]) assert.equal(botChatUrl(invalid), undefined);
  }
});

test('the private example separates the code and task with one space', () => {
  assert.equal(pairingTask('SAMPLE', '这个项目怎么启动？'), 'SAMPLE 这个项目怎么启动？');
});

test('pending Feishu/Lark CLI recovery commands target the exact platform index', () => {
  assert.deepEqual(pendingFeishuCLICommands('shop', []), []);
  assert.deepEqual(
    pendingFeishuCLICommands('shop', [{ type: 'feishu', pairing_pending: false }]),
    [],
  );
  assert.deepEqual(
    pendingFeishuCLICommands('shop', [{ type: 'feishu', pairing_pending: true }]),
    ['cc-connect-next feishu setup --project shop'],
  );
  // First Feishu paired, second Lark pending (plus an unrelated non-Feishu platform before them)
  assert.deepEqual(
    pendingFeishuCLICommands('shop', [
      { type: 'telegram' },
      { type: 'feishu', pairing_pending: false },
      { type: 'lark', pairing_pending: true },
    ]),
    ['cc-connect-next feishu setup --project shop --platform-index 2'],
  );
  assert.deepEqual(
    pendingFeishuCLICommands('my shop', [
      { type: 'feishu', pairing_pending: true },
      { type: 'lark', pairing_pending: true },
    ]),
    [
      "cc-connect-next feishu setup --project 'my shop' --platform-index 1",
      "cc-connect-next feishu setup --project 'my shop' --platform-index 2",
    ],
  );
});
