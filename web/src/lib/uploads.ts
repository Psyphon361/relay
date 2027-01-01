import { checkUploads, hostReachable, uploadFile, uploadRefusal } from './api.ts';
import { UploadQueue, unfinished } from './uploadQueue.ts';
import { createUploadStore } from './uploadStore.ts';

/** One queue for the page, so uploads continue while another view is open. */
export const uploads = new UploadQueue(
  {
    send: (item, file, attempt, onProgress, onSent) => uploadFile(file, item, attempt, onProgress, onSent),
    check: checkUploads,
    refusal: uploadRefusal,
    reachable: hostReachable,
  },
  typeof indexedDB === 'undefined' ? null : createUploadStore(),
);

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible') uploads.wake();
  else uploads.sleep();
});
window.addEventListener('pageshow', () => uploads.wake());
window.addEventListener('online', () => uploads.wake());
window.addEventListener('beforeunload', (event) => {
  if (uploads.getSnapshot().items.some((item) => unfinished(item.status))) event.preventDefault();
});
