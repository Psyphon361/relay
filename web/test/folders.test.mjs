// Run with: pnpm test
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { allFolders, buildFolders, coverOf, rootNamer, sortRows } from '../src/lib/folders.ts';

const file = (relPath, { nodeId = 'pc', nodeName = 'PC', rootId = 'files' } = {}) => ({ id: `${nodeId}/${rootId}/${relPath}`, nodeId, nodeName, rootId, relPath, name: relPath.split('/').pop() });
const rootName = rootNamer('pc', [{ id: 'files', name: 'Files' }, { id: 'usb', name: 'USB' }], []);
/** One line per folder: full name, files directly in it, files in total. */
const outline = (folders) => allFolders(folders).map((f) => `${[...f.parents, f.name].join(' / ')} ${f.items.length} ${f.total}`);

test('folders with files and subfolders', () => {
  const folders = buildFolders([
    file('top.jpg'), file('Trip/a.jpg'), file('Trip/b.jpg'), file('Trip/Day 10/c.jpg'), file('Trip/Day 2/d.jpg'),
    file('Trip/Day 2/Evening/e.jpg'), file('family/f.jpg'), file('Only/Sub/g.jpg'),
  ], rootName, false);
  assert.deepEqual(outline(folders), [
    'family 1 1', 'Only 0 1', 'Only / Sub 1 1', 'Trip 2 5', 'Trip / Day 2 1 2', 'Trip / Day 2 / Evening 1 1', 'Trip / Day 10 1 1', 'Not in a folder 1 1',
  ]);
  assert.deepEqual(folders.map((f) => f.loose), [false, false, false, true]);
  assert.equal(new Set(allFolders(folders).map((f) => f.key)).size, 8);
  // A folder without files of its own borrows a picture from below.
  assert.equal(coverOf(folders[1]).name, 'g.jpg');
});

test('the shared folder and device are named only when needed', () => {
  const local = [file('Trip/a.jpg'), file('Trip/b.jpg', { rootId: 'usb' }), file('c.jpg', { rootId: 'usb' })];
  assert.deepEqual(outline(buildFolders(local, rootName, false)), ['Files / Trip 1 1', 'USB / Trip 1 1', 'USB / Not in a folder 1 1']);
  const both = [...local, file('Trip/x.jpg', { nodeId: 'mac', nodeName: 'Mac' })];
  assert.deepEqual(outline(buildFolders(both, rootName, true)), [
    'Mac / Shared folder / Trip 1 1', 'PC / Files / Trip 1 1', 'PC / USB / Trip 1 1', 'PC / USB / Not in a folder 1 1',
  ]);
  assert.deepEqual(outline(buildFolders([], rootName, false)), []);
});

test('names of shared folders on paired devices', () => {
  const name = rootNamer('pc', [{ id: 'files', name: 'Files' }], [{ nodeId: 'mac', rootId: 'files', relPath: '', title: 'Pictures' }, { nodeId: 'mac', rootId: 'x', relPath: 'Trip', title: 'Trip' }]);
  assert.equal(name({ nodeId: 'pc', rootId: 'files' }), 'Files');
  assert.equal(name({ nodeId: '', rootId: 'files' }), 'Files');
  assert.equal(name({ nodeId: 'mac', rootId: 'files' }), 'Pictures');
  assert.equal(name({ nodeId: 'mac', rootId: 'x' }), 'Shared folder');
});

test('sorting', () => {
  const rows = [{ title: 'b2', size: 5 }, { title: 'B10', size: 5 }, { title: 'a', size: 9 }];
  const order = (by, descending) => sortRows(rows, { by, descending }).map((r) => r.title).join();
  assert.equal(order('title', false), 'a,b2,B10');
  assert.equal(order('title', true), 'B10,b2,a');
  assert.equal(order('size', false), 'b2,B10,a');
  assert.equal(order('size', true), 'a,b2,B10');
  assert.equal(rows[0].title, 'b2');
});
