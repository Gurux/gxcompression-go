// --------------------------------------------------------------------------
// Gurux Ltd
//
// Copyright (c) Gurux Ltd.
//
// This file is part of Gurux Device Framework.
//
// Commit: $Format:%H$
// Date:   $Format:%cI$
//
// This software is available under either of the following licenses:
//
// 1. GNU General Public License, version 2 only (GPL-2.0-only).
//    See the LICENSE file included with this distribution.
//
// 2. A commercial license granted by Gurux Ltd under a separate written
//    agreement. Use under this option requires a valid commercial license
//    and is governed by the terms of that agreement.
//
// If you have not obtained a commercial license from Gurux Ltd,
// use of this software is governed by GPL-2.0-only.
//
// Commercial licensing: https://www.gurux.fi/
//
// SPDX-License-Identifier: GPL-2.0-only OR LicenseRef-Gurux-Commercial
// --------------------------------------------------------------------------

'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { test } = require('node:test');
const { nextTag } = require('./release.cjs');

test('versions start at 1.0.1 and advance numerically without considering prereleases', () => {
  assert.equal(nextTag([]), 'v1.0.1');
  assert.equal(nextTag(['v1.0.1']), 'v1.0.2');
  assert.equal(nextTag(['v1.0.9', 'v1.0.10', 'v1.0.11-rc.1', 'unrelated']), 'v1.0.11');
});

// harness simulates Git, Go and GitHub so tests cannot publish real releases.
function harness({ tagged = false, releaseStatus = 404, failTest = false, initial = false } = {}) {
  const calls = [];
  const tags = tagged ? new Map([['v1.0.1', 'abc']]) : new Map();
  const created = [];
  const module = { exports: {} };
  const execFileSync = (command, args) => {
    calls.push([command, ...args]);
    if (command === 'go') {
      if (failTest) {
        throw new Error('test failure');
      }
      return '';
    }
    if (args[0] === 'rev-list') {
      return 'abc\ndef\n';
    }
    if (args[0] === 'tag' && args[1] === '--list') {
      return [...tags.keys()].join('\n');
    }
    if (args[0] === 'tag' && args[1] === '--points-at') {
      return [...tags].filter(([, sha]) => sha === args[2]).map(([tag]) => tag).join('\n');
    }
    if (args[0] === 'tag' && args[1] === '-a') {
      tags.set(args[2], args[3]);
    }
    return '';
  };
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, 'release.cjs'), 'utf8'), {
    module, require: () => ({ execFileSync }),
  });
  return {
    calls, tags, created,
    run: () => module.exports({
      context: { repo: { owner: 'test', repo: 'test' }, sha: 'def', payload: { before: initial ? '0'.repeat(40) : 'previous' } },
      core: { info() {} },
      github: { rest: { repos: {
        async getReleaseByTag() {
          if (releaseStatus !== 200) {
            throw Object.assign(new Error('API error'), { status: releaseStatus });
          }
          return { data: { id: 1, draft: false } };
        },
        async createRelease(data) { created.push(data); },
      } } },
    }),
  };
}

test('a push containing two commits gets two sequential verified releases without running tests', async () => {
  const h = harness();
  await h.run();
  assert.deepEqual([...h.tags], [['v1.0.1', 'abc'], ['v1.0.2', 'def']]);
  assert.equal(h.created.length, 2);
  assert.deepEqual(h.calls.filter(([command]) => command === 'go'), [
    ['go', 'vet', './...'], ['go', 'build', './...'],
    ['go', 'vet', './...'], ['go', 'build', './...'],
  ]);
});

test('retry completes a missing release without creating another tag for that commit', async () => {
  const h = harness({ tagged: true });
  await h.run();
  assert.equal(h.created[0].tag_name, 'v1.0.1');
  assert.equal(h.calls.filter(([, command]) => command === 'push').length, 1);
});

test('existing releases are not recreated', async () => {
  const h = harness({ tagged: true, releaseStatus: 200 });
  await h.run();
  assert.equal(h.created.length, 0);
});

test('verification failures prevent tagging and publication', async () => {
  const h = harness({ failTest: true });
  await assert.rejects(h.run(), /test failure/);
  assert.equal(h.tags.size, 0);
  assert.equal(h.created.length, 0);
});

test('authentication failures propagate instead of attempting release creation', async () => {
  const h = harness({ releaseStatus: 403 });
  await assert.rejects(h.run(), /API error/);
  assert.equal(h.created.length, 0);
});

test('the initial push releases only its tip', async () => {
  const h = harness({ initial: true });
  await h.run();
  assert.deepEqual([...h.tags], [['v1.0.1', 'def']]);
});
