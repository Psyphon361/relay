import { memo, useState, type ReactNode } from 'react';
import { AlertCircle, Ban, CheckCircle2, ChevronDown, Clock, FileQuestion, Loader2 } from 'lucide-react';
import { uploads } from '../lib/uploads.ts';
import { totals, unfinished, type UploadItem, type UploadStatus } from '../lib/uploadQueue.ts';
import { formatBytes } from '../lib/utils.ts';

const reasons: Record<string, string> = {
  disk_full: 'The host is out of disk space',
  read_only: 'Uploads are turned off on the host',
  invalid_path: 'That subfolder name cannot be used',
  invalid_filename: 'The host cannot use this file name',
  upload_too_large: 'The file is too large for the host',
  network_error: 'The connection was lost',
  unreadable: 'The file cannot be read. It may be a folder, or have been moved or changed',
  upload_failed: 'The host could not save the file',
  invalid_upload: 'The host did not receive the whole file',
};

function describe(item: UploadItem): string {
  switch (item.status) {
    case 'waiting': return 'Waiting';
    case 'uploading': return `Uploading ${item.size ? Math.floor((item.loaded / item.size) * 100) : 0}%`;
    case 'saving': return 'Saving';
    case 'saved': return 'Saved';
    case 'already': return 'Already uploaded';
    case 'failed': return `Failed: ${reasons[item.error ?? ''] ?? 'something went wrong'}`;
    case 'cancelled': return 'Cancelled';
    case 'missing': return 'Not finished. Pick this file again to continue';
  }
}

const looks: Record<UploadStatus, { icon: typeof Clock; color: string }> = {
  uploading: { icon: Loader2, color: 'text-sky-300' },
  saving: { icon: Loader2, color: 'text-sky-300' },
  failed: { icon: AlertCircle, color: 'text-rose-300' },
  missing: { icon: FileQuestion, color: 'text-amber-300' },
  cancelled: { icon: Ban, color: 'text-zinc-400' },
  waiting: { icon: Clock, color: 'text-violet-300' },
  saved: { icon: CheckCircle2, color: 'text-emerald-400' },
  already: { icon: CheckCircle2, color: 'text-emerald-400' },
};

// What needs attention or is moving comes first.
const order = Object.keys(looks) as UploadStatus[];

const filters: { label: string; statuses: UploadStatus[]; on: string; off: string }[] = [
  { label: 'All', statuses: order, on: 'border-white/40 bg-white/20 text-white', off: 'border-white/[0.12] text-zinc-300' },
  { label: 'Uploading', statuses: ['uploading', 'saving'], on: 'border-sky-400/60 bg-sky-400/25 text-sky-100', off: 'border-sky-400/25 text-sky-300' },
  { label: 'Waiting', statuses: ['waiting'], on: 'border-violet-400/60 bg-violet-400/25 text-violet-100', off: 'border-violet-400/25 text-violet-300' },
  { label: 'Saved', statuses: ['saved', 'already'], on: 'border-emerald-400/60 bg-emerald-400/25 text-emerald-100', off: 'border-emerald-400/25 text-emerald-300' },
  { label: 'Failed', statuses: ['failed'], on: 'border-rose-400/60 bg-rose-400/25 text-rose-100', off: 'border-rose-400/25 text-rose-300' },
  { label: 'Pick again', statuses: ['missing'], on: 'border-amber-400/60 bg-amber-400/25 text-amber-100', off: 'border-amber-400/25 text-amber-300' },
  { label: 'Cancelled', statuses: ['cancelled'], on: 'border-zinc-400/60 bg-zinc-400/25 text-zinc-100', off: 'border-zinc-500/40 text-zinc-400' },
];

const button = 'shrink-0 rounded-full border border-white/[0.12] bg-white/[0.05] px-3 py-1.5 text-[11px] font-medium text-zinc-300 transition-colors hover:bg-white/[0.12] hover:text-white focus-visible:outline-2 focus-visible:outline-sky-400';

function RowButton({ item, label, onClick }: { item: UploadItem; label: string; onClick: (id: string) => void }) {
  return <button type="button" className={button} aria-label={`${label}: ${item.name}`} onClick={() => onClick(item.id)}>{label}</button>;
}

const cancel = (id: string) => uploads.cancel(id);
const remove = (id: string) => uploads.remove(id);
const retry = (id: string) => uploads.retry(id);
const sendAnyway = (id: string) => uploads.sendAnyway(id);

// Only rows that change are drawn again, which matters with hundreds of files.
const Row = memo(function Row({ item, root }: { item: UploadItem; root: string }) {
  const { status } = item;
  const { icon: Icon, color } = looks[status];
  const moving = status === 'uploading' || status === 'saving';
  const place = [root, item.relPath ?? item.subdir].filter(Boolean).join('/');
  return (
    <li className="px-4 py-4">
      <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2">
        <div className="flex min-w-[11rem] flex-1 items-center gap-3">
          <Icon className={`h-4 w-4 shrink-0 ${color} ${moving ? 'animate-spin' : ''}`} />
          <div className="min-w-0 flex-1">
            <p className="truncate text-[13px] leading-normal font-medium text-zinc-100">{item.name}</p>
            <p className={`mt-1.5 text-[11px] leading-normal ${color}`}>{describe(item)}</p>
            <p className="mt-1.5 truncate font-mono text-[11px] leading-normal text-zinc-500">{formatBytes(item.size)} · {place}</p>
          </div>
        </div>
        <div className="flex items-center gap-1.5">
          {status === 'uploading' && <RowButton item={item} label="Cancel" onClick={cancel} />}
          {(status === 'failed' || status === 'cancelled') && <RowButton item={item} label="Retry" onClick={retry} />}
          {status === 'already' && <RowButton item={item} label="Upload anyway" onClick={sendAnyway} />}
          {/* The file stays on the host once it is there, so this must not sound like deleting. */}
          {!moving && <RowButton item={item} label={status === 'saved' || status === 'already' ? 'Hide' : 'Remove'} onClick={remove} />}
        </div>
      </div>
      {moving && (
        <div className="mt-3 h-1 overflow-hidden rounded-full bg-white/[0.08]">
          <div className="h-full rounded-full bg-sky-400" style={{ width: `${item.size ? (item.loaded / item.size) * 100 : 100}%` }} />
        </div>
      )}
    </li>
  );
});

function ListButton({ children, onClick }: { children: ReactNode; onClick: () => void }) {
  return <button type="button" className={button} onClick={onClick}>{children}</button>;
}

/** The files of one subfolder. The filters and buttons concern only these. */
function GroupFiles({ items, subdir, root }: { items: UploadItem[]; subdir: string; root: string }) {
  const [selected, setSelected] = useState('All');
  const tabs = filters.map((filter) => ({ ...filter, files: filter.statuses.flatMap((status) => items.filter((item) => item.status === status)) }));
  const count = (label: string) => tabs.find((tab) => tab.label === label)!.files.length;
  const shown = tabs.find((tab) => tab.label === selected)!.files;
  const failed = count('Failed');
  const cancelled = count('Cancelled');
  const clearable = items.some((item) => !unfinished(item.status));
  return (
    <>
      {/* On a phone the filters slide sideways; the fade shows that there are more. */}
      <div role="group" aria-label="Show files" className="no-scrollbar flex gap-1.5 overflow-x-auto px-4 pt-0.5 pb-3 max-sm:pr-10 max-sm:[mask-image:linear-gradient(90deg,#000_calc(100%-2.5rem),transparent)]">
        {/* Empty ones are left out, except the one being looked at. */}
        {tabs.filter((tab) => tab.files.length > 0 || tab.label === selected).map(({ label, files, on, off }) => (
          <button
            key={label}
            type="button"
            aria-pressed={label === selected}
            onClick={() => setSelected(label)}
            className={`shrink-0 rounded-full border px-3 py-1.5 text-[11px] font-medium transition-colors focus-visible:outline-2 focus-visible:outline-sky-400 ${label === selected ? on : `${off} hover:bg-white/[0.08]`}`}
          >
            {label} <span className="font-mono tabular-nums">{files.length}</span>
          </button>
        ))}
      </div>
      {clearable && (
        <div className="flex flex-wrap items-center justify-end gap-2 px-4 pb-3">
          {count('Saved') > 0 && <p className="w-full text-[11px] leading-normal text-zinc-500 sm:mr-auto sm:w-auto">Hiding a file keeps it on the host.</p>}
          {failed > 0 && <ListButton onClick={() => uploads.retryAll('failed', subdir)}>Retry all failed</ListButton>}
          {cancelled > 0 && <ListButton onClick={() => uploads.retryAll('cancelled', subdir)}>Retry all cancelled</ListButton>}
          <ListButton onClick={() => uploads.clear(subdir)}>Clear list</ListButton>
        </div>
      )}
      {shown.length > 0 ? (
        <ul className="max-h-[32rem] divide-y divide-white/[0.05] overflow-y-auto border-t border-white/[0.05]">
          {shown.map((item) => <Row key={item.id} item={item} root={root} />)}
        </ul>
      ) : <p className="border-t border-white/[0.05] p-5 text-center text-xs text-zinc-500">No files here right now.</p>}
    </>
  );
}

interface UploadListProps {
  items: UploadItem[];
  /** Name of the upload folder. */
  root: string;
  /** The subfolder to show; undefined picks one, and null shows none. */
  open: string | null | undefined;
  onOpen: (subdir: string | null) => void;
}

/** One group per subfolder, with one of them open at a time. */
export function UploadList({ items, root, open, onOpen }: UploadListProps) {
  const groups = new Map<string, UploadItem[]>();
  for (const item of items) {
    const group = groups.get(item.subdir);
    if (group) group.push(item);
    else groups.set(item.subdir, [item]);
  }
  // Without a choice, or after the chosen one was cleared, follow the uploads.
  const moving = items.find((item) => item.status === 'uploading' || item.status === 'saving') ?? items[0];
  const shown = open === null || (open !== undefined && groups.has(open)) ? open : moving.subdir;
  return (
    <section className="space-y-3" aria-label="Files">
      {[...groups].map(([subdir, files], index) => {
        const { done, count, failed, percent } = totals(files);
        const expanded = subdir === shown;
        const name = [root, ...subdir.split('/')].filter(Boolean).join(' / ');
        const panel = `upload-group-${index}`;
        return (
          <div key={subdir} className="overflow-hidden rounded-2xl border border-white/[0.07] bg-[#111114]/80">
            <div className="flex items-start gap-3 px-4 pt-3.5 pb-3 sm:items-center">
              <h3 className="min-w-0 flex-1">
                <button
                  type="button"
                  aria-expanded={expanded}
                  aria-controls={expanded ? panel : undefined}
                  onClick={() => onOpen(expanded ? null : subdir)}
                  className="flex w-full items-start gap-2 rounded-md text-left focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-sky-400"
                >
                  <ChevronDown className={`mt-0.5 h-4 w-4 shrink-0 text-zinc-400 transition-transform ${expanded ? '' : '-rotate-90'}`} />
                  <span className="flex min-w-0 flex-1 flex-col gap-x-3 gap-y-1.5 sm:flex-row sm:items-baseline">
                    <span className="text-[13px] font-semibold break-words text-zinc-100 sm:min-w-0">{name}</span>
                    {' '}
                    <span className="shrink-0 text-xs text-zinc-400">
                      {count > 0 ? `${done} of ${count}` : 'Cancelled'}{' '}
                      {failed > 0 && <span className="ml-2 font-semibold text-rose-300">{failed} failed</span>}
                    </span>
                  </span>
                </button>
              </h3>
              {files.some((item) => item.status === 'waiting' || item.status === 'uploading') && (
                <button type="button" className={button} aria-label={`Cancel all in ${name}`} onClick={() => uploads.cancelAll(subdir)}>Cancel</button>
              )}
            </div>
            <div className="mx-4 mb-3.5 h-1 overflow-hidden rounded-full bg-white/[0.08]">
              <div className="h-full rounded-full bg-gradient-to-r from-sky-500 to-cyan-300" style={{ width: `${percent}%` }} />
            </div>
            {expanded && <div id={panel}><GroupFiles items={files} subdir={subdir} root={root} /></div>}
          </div>
        );
      })}
    </section>
  );
}
