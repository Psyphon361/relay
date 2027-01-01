// Run with: pnpm test
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError } from '../src/lib/api.ts';
import { pickNext, totals, UploadQueue } from '../src/lib/uploadQueue.ts';
import { abandoned } from '../src/lib/uploadStore.ts';

const MB = 1024 * 1024;
const tick = () => new Promise((resolve) => setTimeout(resolve, 5));

function fakeFile(name, size = MB, modified = 1000) {
  return { name, size, lastModified: modified, slice: () => ({ arrayBuffer: async () => new ArrayBuffer(1) }) };
}

/** A host whose answers the test decides. */
function fakeHost() {
  const host = {
    sent: [], running: new Map(), saved: new Map(), checks: 0, up: true,
    refusals: new Map(),
    send(item, _file, attempt, onProgress, onSent) {
      const upload = { item, onProgress, onSent };
      upload.promise = new Promise((resolve, reject) => {
        upload.finish = () => { host.running.delete(item.name); resolve({ relPath: item.name }); };
        // The browser sees a broken connection instead of the host's answer.
        upload.refuse = (code) => { host.refusals.set(attempt, code); upload.fail('network_error'); };
        upload.fail = (code, status = 0) => { host.running.delete(item.name); reject(new ApiError(status, code, code)); };
      });
      host.sent.push(item.name);
      host.running.set(item.name, upload);
      return { promise: upload.promise, abort: () => upload.fail('aborted') };
    },
    async check(_subdir, files) {
      host.checks++;
      return files.map((f) => host.saved.get(f.name) ?? '');
    },
    refusal: async (attempt) => { if (!host.up) throw new Error('offline'); return host.refusals.get(attempt) ?? ''; },
    reachable: async () => host.up,
  };
  return host;
}

/** Shared by the queues of several tabs, or of one tab before and after a reload. */
function fakeStorage() {
  const items = new Map();
  const files = new Map();
  let owners = 0;
  return {
    items, files,
    tab() {
      const owner = `tab${++owners}`;
      return {
        async restore(node) {
          return [...items.values()].filter((r) => r.node === node).sort((a, b) => a.added - b.added)
            .map((r) => { items.set(r.id, { ...r, owner }); return { ...r, file: files.get(r.id) }; });
        },
        async save(records) { for (const r of records) items.set(r.id, { ...r, owner }); },
        async copyFile(id, file) { if (items.has(id)) files.set(id, file); },
        async remove(ids) { for (const id of ids) { items.delete(id); files.delete(id); } },
        async clear() { items.clear(); files.clear(); },
        async owns(id) { return items.get(id)?.owner === owner; },
      };
    },
  };
}

async function newQueue(host, store = null, parallel = 3) {
  const queue = new UploadQueue(host, store);
  await queue.start('node', parallel);
  return queue;
}

const statuses = (queue) => Object.fromEntries(queue.getSnapshot().items.map((i) => [i.name, i.status]));
const idOf = (queue, name) => queue.getSnapshot().items.find((i) => i.name === name).id;

test('small files go first and large files follow one at a time, smallest first', async () => {
  const host = fakeHost();
  const queue = await newQueue(host);
  queue.add([fakeFile('big', 2000 * MB), fakeFile('a'), fakeFile('b'), fakeFile('medium', 60 * MB), fakeFile('c'), fakeFile('d')], '');
  await tick();
  assert.deepEqual(host.sent, ['a', 'b', 'c']);
  host.running.get('a').finish();
  await tick();
  assert.deepEqual([...host.running.keys()], ['b', 'c', 'd']);
  for (const name of ['b', 'c', 'd']) { host.running.get(name)?.finish(); await tick(); }
  assert.deepEqual([...host.running.keys()], ['medium']);
  // A photo added now does not wait for the video.
  queue.add([fakeFile('late')], '');
  await tick();
  assert.deepEqual([...host.running.keys()], ['medium', 'late']);
  host.running.get('medium').finish();
  await tick();
  assert.deepEqual([...host.running.keys()], ['late', 'big']);
});

test('one at a time means one, whatever the size', () => {
  const item = (name, size, status) => ({ id: name, name, size, status });
  const all = () => true;
  assert.equal(pickNext([item('big', 100 * MB, 'saving'), item('a', 1, 'waiting')], all, 1), undefined);
  assert.equal(pickNext([item('big', 100 * MB, 'uploading'), item('a', 1, 'waiting')], all, 2).name, 'a');
  assert.equal(pickNext([item('big', 100 * MB, 'uploading'), item('big2', 90 * MB, 'waiting')], all, 5), undefined);
});

test('one failed file does not affect the others', async () => {
  const host = fakeHost();
  const queue = await newQueue(host);
  let idle = 0;
  queue.onIdle = (saved) => { idle = saved; };
  queue.add(['a', 'b', 'c'].map((n) => fakeFile(n)), '');
  await tick();
  host.running.get('a').finish();
  host.running.get('b').fail('invalid_filename', 400);
  host.running.get('c').finish();
  await tick();
  assert.deepEqual(statuses(queue), { a: 'saved', b: 'failed', c: 'saved' });
  assert.equal(queue.getSnapshot().items[1].error, 'invalid_filename');
  assert.equal(idle, 2);
  queue.retryAll('failed');
  await tick();
  assert.deepEqual([...host.running.keys()], ['b']);
});

test('cancel, remove and clear', async () => {
  const host = fakeHost();
  const queue = await newQueue(host, null, 1);
  queue.add(['a', 'b', 'c', 'd'].map((n) => fakeFile(n)), '');
  await tick();
  queue.remove(idOf(queue, 'b'));
  queue.cancel(idOf(queue, 'a'));
  await tick();
  assert.deepEqual(statuses(queue), { a: 'cancelled', c: 'uploading', d: 'waiting' });
  assert.deepEqual(host.sent, ['a', 'c']);
  // Once a file has arrived it can be neither cancelled nor removed.
  host.running.get('c').onSent();
  queue.cancel(idOf(queue, 'c'));
  queue.remove(idOf(queue, 'c'));
  queue.cancelAll();
  assert.deepEqual(statuses(queue), { a: 'cancelled', c: 'saving', d: 'cancelled' });
  host.running.get('c').finish();
  await tick();
  queue.retry(idOf(queue, 'd'));
  await tick();
  assert.deepEqual(statuses(queue), { a: 'cancelled', c: 'saved', d: 'uploading' });
  queue.clear();
  assert.deepEqual(statuses(queue), { d: 'uploading' });
  queue.remove(idOf(queue, 'd'));
  await tick();
  assert.deepEqual(statuses(queue), {});
  assert.equal(host.running.size, 0);
});

test('a subfolder can be cancelled, retried and cleared on its own', async () => {
  const host = fakeHost();
  const queue = await newQueue(host, null, 2);
  queue.add([fakeFile('t1'), fakeFile('t2')], 'Trip');
  queue.add([fakeFile('t3')], ' /Trip/ ');
  queue.add([fakeFile('f1'), fakeFile('f2')], 'Family');
  queue.add([fakeFile('m1')], '');
  await tick();
  const inFolder = (subdir) => queue.getSnapshot().items.filter((i) => i.subdir === subdir);
  assert.equal(inFolder('Trip').length, 3);
  assert.deepEqual([...host.running.keys()], ['t1', 't2']);
  queue.cancelAll('Trip');
  await tick();
  assert.deepEqual(statuses(queue), { t1: 'cancelled', t2: 'cancelled', t3: 'cancelled', f1: 'uploading', f2: 'uploading', m1: 'waiting' });
  host.running.get('f1').fail('invalid_filename', 400);
  host.running.get('f2').finish();
  await tick();
  assert.deepEqual(totals(inFolder('Family')), { done: 1, count: 2, failed: 1, loaded: MB, size: MB, percent: 100 });
  // The upload folder itself is a group too, not a way of saying "all".
  queue.cancelAll('');
  await tick();
  queue.retryAll('cancelled', '');
  queue.retryAll('failed', 'Trip');
  await tick();
  assert.deepEqual(statuses(queue), { t1: 'cancelled', t2: 'cancelled', t3: 'cancelled', f1: 'failed', f2: 'saved', m1: 'uploading' });
  queue.clear('Family');
  assert.deepEqual(statuses(queue), { t1: 'cancelled', t2: 'cancelled', t3: 'cancelled', m1: 'uploading' });
  queue.clear();
  assert.deepEqual(statuses(queue), { m1: 'uploading' });
});

test('files the host already has are skipped, unless sent anyway', async () => {
  const host = fakeHost();
  host.saved.set('a', 'trip/a');
  const queue = await newQueue(host);
  queue.add([fakeFile('a'), fakeFile('b'), fakeFile('b')], 'trip');
  await tick();
  assert.deepEqual(statuses(queue), { a: 'already', b: 'uploading' });
  assert.equal(queue.getSnapshot().items[0].relPath, 'trip/a');
  queue.sendAnyway(idOf(queue, 'a'));
  await tick();
  assert.deepEqual(host.sent, ['b', 'a']);
});

test('a full disk stops the rest', async () => {
  const host = fakeHost();
  const queue = await newQueue(host, null, 1);
  queue.add(['a', 'b', 'c'].map((n) => fakeFile(n)), '');
  await tick();
  host.running.get('a').fail('disk_full', 507);
  await tick();
  assert.deepEqual(statuses(queue), { a: 'failed', b: 'failed', c: 'failed' });
  assert.deepEqual(host.sent, ['a']);
});

test('a refusal behind a broken connection is reported and not repeated', async () => {
  const host = fakeHost();
  const queue = await newQueue(host, null, 1);
  queue.add(['a', 'b', 'c', 'd'].map((n) => fakeFile(n)), '');
  await tick();
  host.running.get('a').refuse('invalid_filename');
  await tick();
  assert.equal(queue.getSnapshot().items[0].error, 'invalid_filename');
  // The host noticed the lost connection too. That is not a refusal.
  host.running.get('b').refuse('invalid_upload');
  await tick();
  // The next file takes its turn, and this one is still to come.
  assert.deepEqual(statuses(queue), { a: 'failed', b: 'waiting', c: 'uploading', d: 'waiting' });
  host.running.get('c').refuse('disk_full');
  await tick();
  assert.deepEqual(statuses(queue), { a: 'failed', b: 'failed', c: 'failed', d: 'failed' });
  assert.equal(queue.getSnapshot().items[3].error, 'disk_full');
  assert.deepEqual(host.sent, ['a', 'b', 'c']);
});

test('uploads continue when the host is back', async () => {
  const host = fakeHost();
  const queue = await newQueue(host, null, 2);
  queue.add(['a', 'b', 'c'].map((n) => fakeFile(n)), '');
  await tick();
  host.up = false;
  host.running.get('a').fail('network_error');
  host.running.get('b').fail('network_error');
  await tick();
  assert.equal(queue.getSnapshot().offline, true);
  assert.deepEqual(statuses(queue), { a: 'waiting', b: 'waiting', c: 'waiting' });
  // The host saved one of them before the connection was lost.
  host.up = true;
  host.saved.set('a', 'a');
  queue.wake();
  await tick();
  assert.equal(queue.getSnapshot().offline, false);
  assert.deepEqual(statuses(queue), { a: 'already', b: 'uploading', c: 'uploading' });
});

test('a file that keeps failing is given up, but not because of a locked phone', async () => {
  const host = fakeHost();
  const queue = await newQueue(host);
  queue.add([fakeFile('a')], '');
  await tick();
  for (let i = 0; i < 5; i++) {
    queue.sleep();
    host.running.get('a').fail('network_error');
    queue.wake();
    await tick();
    assert.equal(statuses(queue).a, 'uploading');
  }
  for (let i = 0; i < 3; i++) { host.running.get('a').fail('network_error'); await tick(); }
  assert.equal(statuses(queue).a, 'failed');
});

test('a folder or deleted file is reported at once', async () => {
  const host = fakeHost();
  const queue = await newQueue(host);
  queue.add([{ ...fakeFile('folder'), slice: () => ({ arrayBuffer: async () => { throw new Error('gone'); } }) }], '');
  await tick();
  host.running.get('folder').fail('network_error');
  await tick();
  assert.equal(queue.getSnapshot().items[0].error, 'unreadable');
});

test('a missing PIN pauses the queue until it is entered', async () => {
  const host = fakeHost();
  const queue = await newQueue(host, null, 1);
  queue.add([fakeFile('a'), fakeFile('b')], '');
  await tick();
  host.running.get('a').fail('unauthorized', 401);
  await tick();
  assert.deepEqual(statuses(queue), { a: 'waiting', b: 'waiting' });
  assert.equal(host.running.size, 0);
  await queue.start('node', 1);
  await tick();
  assert.deepEqual(statuses(queue), { a: 'uploading', b: 'waiting' });
});

test('uploads restart after a reload', async () => {
  const storage = fakeStorage();
  const before = await newQueue(fakeHost(), storage.tab(), 1);
  before.add([fakeFile('a'), fakeFile('b'), fakeFile('video', 2000 * MB), fakeFile('no'), fakeFile('gone')], 'trip');
  await tick();
  before.cancel(idOf(before, 'no'));
  before.remove(idOf(before, 'gone'));
  await tick();

  const host = fakeHost();
  const after = await newQueue(host, storage.tab(), 1);
  await tick();
  assert.deepEqual(statuses(after), { a: 'uploading', b: 'waiting', video: 'missing', no: 'cancelled' });
  assert.equal(after.getSnapshot().items[0].subdir, 'trip');
  // Picking the video again continues it in its folder, even with a new date.
  after.add([fakeFile('video', 2000 * MB, 2000)], '');
  assert.deepEqual(statuses(after), { a: 'uploading', b: 'waiting', video: 'waiting', no: 'cancelled' });
  for (const name of ['a', 'b', 'video']) { host.running.get(name).finish(); await tick(); }
  after.clear();
  await tick();
  assert.equal(storage.items.size + storage.files.size, 0);
});

test('a tab woken after another one took over sends nothing twice', async () => {
  const storage = fakeStorage();
  const [frozenHost, host] = [fakeHost(), fakeHost()];
  const frozen = await newQueue(frozenHost, storage.tab(), 1);
  frozen.add([fakeFile('a'), fakeFile('b')], '');
  await tick();
  const other = await newQueue(host, storage.tab(), 2);
  await tick();
  assert.deepEqual(host.sent, ['a', 'b']);
  frozenHost.running.get('a').fail('network_error');
  await tick();
  assert.deepEqual(frozenHost.sent, ['a']);
  assert.deepEqual(statuses(frozen), {});
  assert.deepEqual(statuses(other), { a: 'uploading', b: 'uploading' });
});

test('uploads work without browser storage', async () => {
  const broken = async () => { throw new Error('denied'); };
  const host = fakeHost();
  const queue = await newQueue(host, { restore: broken, save: broken, copyFile: broken, remove: broken, clear: broken, owns: broken });
  queue.add([fakeFile('a')], '');
  await tick();
  host.running.get('a').finish();
  await tick();
  assert.deepEqual(statuses(queue), { a: 'saved' });
});

test('uploads do not wait for browser storage that never answers', async () => {
  const never = () => new Promise(() => {});
  const host = fakeHost();
  const queue = new UploadQueue(host, { restore: never, save: never, copyFile: never, remove: never, clear: never, owns: never }, 50);
  const started = queue.start('node', 1);
  queue.add([fakeFile('a'), fakeFile('b')], '');
  await started;
  await new Promise((resolve) => setTimeout(resolve, 150));
  assert.deepEqual(host.sent, ['a']);
  // It is not waited for again.
  host.running.get('a').finish();
  await tick();
  assert.deepEqual(host.sent, ['a', 'b']);
});

test('a file is not sent twice because the host could not be asked', async () => {
  for (const error of [new TypeError('Failed to fetch'), new ApiError(401, 'unauthorized', 'unauthorized')]) {
    const host = fakeHost();
    const queue = await newQueue(host);
    queue.add([fakeFile('a'), fakeFile('b')], '');
    queue.add([fakeFile('c')], 'trip');
    await tick();
    // The host saves it, but the answer is lost and so is the next question.
    host.saved.set('a', 'a');
    const { check } = host;
    host.check = async () => { throw error; };
    host.running.get('a').fail('network_error');
    queue.add([fakeFile('d')], 'trip');
    await tick();
    assert.deepEqual(host.sent, ['a', 'b', 'c']);
    assert.equal(statuses(queue).a, 'waiting');
    assert.equal(statuses(queue).d, 'waiting');
    host.check = check;
    if (error instanceof ApiError) await queue.start('node', 3);
    else queue.wake();
    await tick();
    assert.deepEqual(host.sent, ['a', 'b', 'c', 'd']);
    assert.equal(statuses(queue).a, 'already');
  }
});

test('a host that cannot answer the question is sent the file anyway', async () => {
  const host = fakeHost();
  const queue = await newQueue(host);
  host.check = async () => { throw new ApiError(500, 'unavailable'); };
  queue.add([fakeFile('a')], '');
  await tick();
  assert.deepEqual(host.sent, ['a']);
});

test('logging out stops uploads and leaves nothing behind', async () => {
  const storage = fakeStorage();
  const host = fakeHost();
  const queue = await newQueue(host, storage.tab(), 1);
  let idle = 0;
  queue.onIdle = () => { idle++; };
  queue.add(['a', 'b', 'c'].map((n) => fakeFile(n)), '');
  await tick();
  host.running.get('a').finish();
  await tick();
  queue.cancel(idOf(queue, 'c'));
  await tick();
  assert.ok(storage.files.size > 0);
  queue.reset();
  await tick();
  assert.deepEqual(statuses(queue), {});
  assert.equal(storage.items.size + storage.files.size + host.running.size + idle, 0);
  // The next person starts with an empty list.
  await queue.start('node', 1);
  queue.add([fakeFile('d')], '');
  await tick();
  assert.deepEqual(statuses(queue), { d: 'uploading' });
});

test('unfinished uploads are kept for 30 days', () => {
  const day = 24 * 60 * 60 * 1000;
  assert.equal(abandoned({ added: 0 }, 30 * day), false);
  assert.equal(abandoned({ added: 0 }, 30 * day + 1), true);
});
