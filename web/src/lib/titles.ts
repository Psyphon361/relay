// Display-only cleanup of release-style file and folder names.
// Search, grouping and sorting keep using the raw names.

export interface ReleaseName {
  title: string;
  year?: number;
  tags: string[];
}

const YEAR = /^(19\d\d|20\d\d)$/;
const MAX_YEAR = new Date().getFullYear() + 1;
const PAREN_YEAR_MARK = '\u0001';

// Tokens that never belong to a title: everything from the first one is dropped.
const TECH =
  /^(?:(?:bd|hd|web)?-?(?:2160|1080|720|576|480)[pi]|4k|x26[45]|hevc|avc|web-?dl|web-?rip|blu-?ray|bd-?rip|br-?rip|hdtv|dvd-?rip|remux|10-?bit)(?:-[a-z0-9]+)?$/i;
const SEASON_CODE = /^s\d{1,2}(?:e\d{1,3})?$/i;

// Dropped only from the end, and only when something was already cut off.
const TRAILING_NOISE =
  /(?:[\s~+|([{-]+|\b(?:season \d{1,2}|(?:extended|uncut|directors?|director's) cut|complete|dual(?: audio)?|multi(?: audio)?|extended|uncut|remastered|theatrical|unrated|proper|repack|imax|hindi|hin|english|eng|sdr|hdr(?:10)?|dv|amzn|nf|dsnp|jhs))$/i;

function prepare(raw: string): string {
  return raw
    .replace(/\[[^\]]*\]/g, ' ')
    .replace(/_/g, ' ')
    .replace(/\bh[ .]?(26[45])\b/gi, 'x$1');
}

function trimEdges(value: string, cut: boolean): string {
  let out = value.replace(/\s+/g, ' ').trim();
  let previous = '';
  while (cut && out !== previous) {
    previous = out;
    out = out.replace(TRAILING_NOISE, '').replace(/[\s.:]+$/, '');
  }
  return out.replace(/^[\s\-~.]+/, '').replace(/\.?[\s\-~]+$/, '').trim();
}

function qualityTags(raw: string): string[] {
  const has = (pattern: string) => new RegExp(`(?:^|[^a-z0-9])(?:${pattern})(?![a-z0-9])`, 'i').test(raw.replace(/_/g, ' '));
  const tags: string[] = [];
  if (has('4k|(?:bd)?2160p')) tags.push('4K');
  else if (has('(?:bd)?1080p')) tags.push('1080p');
  else if (has('(?:bd)?720p')) tags.push('720p');
  if (has('hdr(?:10)?')) tags.push('HDR');
  if (has('hevc|x265|h[ .]?265')) tags.push('HEVC');
  if (has('10[ -]?bit')) tags.push('10-bit');
  return tags;
}

export function parseReleaseName(raw: string): ReleaseName {
  const tags = qualityTags(raw);
  let year: number | undefined;

  let text = prepare(raw).replace(/\(([^()]*)\)/g, (whole, inner: string) => {
    const words = inner.trim().split(/[\s.]+/);
    if (words.length === 1 && YEAR.test(words[0])) {
      year = Number(words[0]);
      return ` ${PAREN_YEAR_MARK} `;
    }
    return words.some((word) => TECH.test(word)) ? ' ' : whole;
  });
  if (!/\s/.test(text.trim())) text = text.replace(/\./g, ' ');

  const words = text.split(/\s+/).filter(Boolean);
  let end = words.findIndex(
    (word, index) => word === PAREN_YEAR_MARK || (index > 0 && (TECH.test(word) || SEASON_CODE.test(word))),
  );
  if (end === -1) end = words.length;

  // A bare year is the last plausible one that is not the first word ("1917", "2001 A Space Odyssey").
  if (year === undefined) {
    for (let i = words.length - 1; i > 0; i--) {
      if (YEAR.test(words[i]) && Number(words[i]) <= MAX_YEAR) {
        year = Number(words[i]);
        end = Math.min(end, i);
        break;
      }
    }
  }

  const cut = end < words.length;
  const title = trimEdges(
    words.slice(0, end).filter((word) => word !== PAREN_YEAR_MARK).join(' '),
    cut,
  );
  if (title.length <= 1) return { title: raw, year, tags };
  return { title, year, tags };
}

const EPISODE_MARK = /(?:^|[^a-z0-9])(?:s\d{1,2}[ ._-]*e(\d{1,3})|\d{1,2}x(\d{2}))(?!\d)/i;
const LEADING_NUMBER = /^(?:(?:episode|e)[ ._-]*(\d{1,3})(?![a-z0-9])|(\d{1,3})(?=$|\s*[.-]))/i;

export function episodeTitle(raw: string, _season?: number, episode?: number): string {
  const text = prepare(raw).replace(/\([^()]*(?:\d{3,4}p|x26[45]|hevc|web-?dl|web-?rip)[^()]*\)/gi, ' ');
  const mark = EPISODE_MARK.exec(text) ?? LEADING_NUMBER.exec(text.trim());
  if (!mark) return parseReleaseName(raw).title;

  const source = EPISODE_MARK.test(text) ? text : text.trim();
  let rest = source.slice(mark.index + mark[0].length).replace(/^[\s.\-–:]+/, '');
  // Keep dots in purely numeric titles such as "1.23.45".
  const numeric = /^(\d{1,2}(?:\.\d{1,2})+)(?=$|[. ])/.exec(rest);
  if (numeric) return numeric[1];
  if (!/\s/.test(rest)) rest = rest.replace(/\./g, ' ');

  const words = rest.split(/\s+/).filter(Boolean);
  let end = words.findIndex((word) => TECH.test(word));
  if (end === -1) end = words.length;
  const title = trimEdges(words.slice(0, end).join(' '), end < words.length);
  if (title.length > 1) return title;

  const number = episode ?? Number(mark[1] ?? mark[2]);
  return Number.isFinite(number) ? `Episode ${number}` : raw;
}
