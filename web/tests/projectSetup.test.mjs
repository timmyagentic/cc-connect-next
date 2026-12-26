import assert from 'node:assert/strict';
import test from 'node:test';
import { projectNameForDirectory } from '../src/pages/Projects/projectSetup.ts';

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
