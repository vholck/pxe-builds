// Upstream watch: follows the entries of .github/upstream-watch.json (posted
// patch series, Patchwork searches, GitHub PRs/issues/searches, fork branches,
// master files, tags and releases, matches on other web pages, the digest a
// container image tag points to) and reports what changed since the last run.
//
// State lives in one GitHub issue labelled "upstream-watch" (a compressed
// snapshot in an HTML comment of its body). A change is posted as a comment
// on that issue and marked with the label "upstream-change"; a Claude session
// in this repository is told about it at start (.claude/hooks/) and removes
// the label after updating UPSTREAM-TRACKING.md. Nothing is committed.
//
// Environment: GITHUB_TOKEN (issues: write), GITHUB_REPOSITORY (owner/repo).
// DRY_RUN=1 prints the report instead of touching the issue.

import fs from 'node:fs';
import zlib from 'node:zlib';

const CONFIG = '.github/upstream-watch.json';
const LABEL = 'upstream-watch';
const CHANGE_LABEL = 'upstream-change';
const TITLE = 'Upstream watch';
const STATE_RE = /<!-- upstream-watch-state\n([A-Za-z0-9+/=\n]+)\n-->/;
const TOKEN = process.env.GITHUB_TOKEN;
const REPO = process.env.GITHUB_REPOSITORY;
const DRY = process.env.DRY_RUN === '1';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function http(url, { gh = false, raw = false, method = 'GET', body } = {}) {
  const headers = { 'User-Agent': 'upstream-watch (github.com/' + (REPO || 'local') + ')' };
  if (gh) {
    headers.Accept = raw ? 'application/vnd.github.raw' : 'application/vnd.github+json';
    if (TOKEN) headers.Authorization = `Bearer ${TOKEN}`;
  }
  if (body) headers['Content-Type'] = 'application/json';
  let last;
  // patchwork.ozlabs.org answers back-to-back searches with 502: space them out
  const patchwork = url.includes('patchwork.');
  if (patchwork) await sleep(10000);
  for (let attempt = 0; attempt < (patchwork ? 5 : 3); attempt++) {
    try {
      // Patchwork searches can take a minute; nothing should hang the run
      const res = await fetch(url, { method, headers, body: body ? JSON.stringify(body) : undefined, signal: AbortSignal.timeout(120000) });
      if (res.status === 404) return null;
      if (res.ok) return raw ? res.text() : res.status === 204 ? null : res.json();
      last = new Error(`${method} ${url}: HTTP ${res.status}`);
      if (res.status < 500 && res.status !== 429 && res.status !== 403) break;
    } catch (e) {
      last = e;
    }
    await sleep((patchwork ? 30000 : 3000) * (attempt + 1));
  }
  throw last;
}

const ghApi = (path, opts = {}) => http(`https://api.github.com${path}`, { ...opts, gh: true });
const short = (s, n = 90) => (s.length > n ? s.slice(0, n - 1) + '…' : s);

// ── one function per entry type: returns { value, items? } ───────────────────
// value: compact snapshot for comparison; items: id -> text for new-item reports

async function patchworkSeries(e) {
  const s = await http(`${e.server}/api/series/${e.series}/`);
  if (!s) return { value: { missing: true } };
  const patches = await http(`${e.server}/api/patches/?series=${e.series}&per_page=100`);
  const states = {};
  for (const p of patches) states[p.id] = p.state;
  return {
    value: { version: s.version, states },
    label: `series ${e.series} "${s.name}" v${s.version} (${s.submitter.name})`,
    names: Object.fromEntries(patches.map((p) => [p.id, p.name])),
    link: s.web_url,
  };
}

async function patchworkSearch(e) {
  const url = `${e.server}/api/patches/?project=${encodeURIComponent(e.project)}&q=${encodeURIComponent(e.q)}&order=-date&per_page=30`;
  const list = await http(url);
  const value = {};
  const items = {};
  for (const p of list) {
    value[p.id] = p.state;
    items[p.id] = `${p.date.slice(0, 10)} ${p.state}: ${short(p.name)} (${p.submitter.name}) ${p.web_url}`;
  }
  return { value, items };
}

async function githubItem(e) {
  const i = await ghApi(`/repos/${e.repo}/issues/${e.number}`);
  if (!i) return { value: { missing: true } };
  const merged = i.pull_request ? (i.pull_request.merged_at ? 'merged' : '') : '';
  return {
    value: { state: merged || i.state, comments: i.comments, updated: i.updated_at },
    label: `${e.repo}#${e.number} "${short(i.title, 70)}"`,
    link: i.html_url,
  };
}

async function githubSearch(e) {
  const r = await ghApi(`/search/issues?q=${encodeURIComponent(e.q)}&sort=updated&order=desc&per_page=30`);
  const value = {};
  const items = {};
  for (const i of r.items) {
    const key = `${i.repository_url.split('/repos/')[1]}#${i.number}`;
    const kind = i.pull_request ? 'PR' : 'issue';
    value[key] = `${i.state}/${i.comments}`;
    items[key] = `${kind} ${key} ${i.state}, ${i.comments} comments, updated ${i.updated_at.slice(0, 10)}: ${short(i.title)} ${i.html_url}`;
  }
  await sleep(2500); // search API: 30 requests a minute
  return { value, items };
}

// With 'skip' (a regex on branch names) the branches that match are left out:
// a dependency bot's branch moves every few days and never carries the work
// the entry is there to follow.
async function githubBranches(e) {
  const skip = e.skip ? new RegExp(e.skip) : null;
  const list = (await ghApi(`/repos/${e.repo}/branches?per_page=100`)).filter((b) => !skip || !skip.test(b.name));
  return { value: Object.fromEntries(list.map((b) => [b.name, b.commit.sha.slice(0, 10)])) };
}

// Every commit since the last run is reported with its whole message and the
// number of files it changes, not only the newest head: a branch often moves
// by several commits a day, and a commit's first line rarely names all it does
// (raspberrypi/firmware puts one line per kernel change in a single commit).
// With 'paths' (a regex on file paths) each commit also says which of the
// files it changes match, so a commit that touches what a build takes stands
// out from one that does not.
const COMMITS_LISTED = 30;

async function githubCommits(e, old) {
  const list = await ghApi(`/repos/${e.repo}/commits?sha=${encodeURIComponent(e.branch)}&per_page=1`);
  const c = list[0];
  const head = c.sha.slice(0, 10);
  const now = {
    value: { head },
    label: `${e.repo} ${e.branch} at ${head} ${c.commit.committer.date.slice(0, 10)}`,
    link: c.html_url,
  };
  if (!old || !old.head || old.head === head) return now;
  const cmp = await ghApi(`/repos/${e.repo}/compare/${old.head}...${c.sha}`);
  if (!cmp || cmp.status === 'diverged' || cmp.status === 'behind') {
    now.rewritten = cmp ? cmp.status : 'old head not found';
    return now;
  }
  now.link = cmp.html_url;
  now.total = cmp.total_commits;
  const re = e.paths ? new RegExp(e.paths) : null;
  // compare lists oldest first; keep the newest COMMITS_LISTED
  const picked = cmp.commits.slice(-COMMITS_LISTED);
  now.commits = [];
  for (const k of picked) {
    // the files of one commit come 300 to a page (GitHub serves 3000 at most)
    const files = [];
    for (let page = 1; page <= 10; page++) {
      const full = await ghApi(`/repos/${e.repo}/commits/${k.sha}?per_page=300&page=${page}`);
      const got = (full.files || []).map((f) => f.filename);
      files.push(...got);
      if (got.length < 300) break;
    }
    let matched = re ? files.filter((f) => re.test(f)) : null;
    // GitHub lists 3000 files of a commit at most; past that, compare the
    // folders the 'paths' regex names (entry 'path_dirs') between the commit
    // and its parent, by blob hash: exact, whatever the commit's size
    let capped = files.length >= 3000;
    if (re && capped && e.path_dirs && k.parents.length) {
      const changed = new Set(matched);
      for (const dir of e.path_dirs) {
        const [a, b] = await Promise.all([k.parents[0].sha, k.sha].map((ref) => ghApi(`/repos/${e.repo}/contents/${dir}?ref=${ref}`)));
        const before = Object.fromEntries((a || []).map((x) => [x.path, x.sha]));
        for (const x of b || []) if (re.test(x.path) && before[x.path] !== x.sha) changed.add(x.path);
        for (const p of Object.keys(before)) if (re.test(p) && !(b || []).some((x) => x.path === p)) changed.add(p);
      }
      matched = [...changed];
      capped = false;
    }
    now.commits.push({
      sha: k.sha.slice(0, 10),
      date: k.commit.committer.date.slice(0, 10),
      message: k.commit.message.trim(),
      files: files.length,
      capped,
      matched,
    });
  }
  return now;
}

function commitLines(e, now) {
  if (now.rewritten) return [`**history rewritten** (${now.rewritten}): the old head is not an ancestor any more; read the branch by hand`];
  if (!now.commits) return [`new commits: ${now.label}`];
  const lines = [];
  const hits = now.commits.filter((k) => k.matched && k.matched.length).length;
  let head = `${now.total} new commit(s)`;
  if (e.paths) head += `, ${hits} change files matching \`${e.paths}\``;
  if (now.total > now.commits.length) head += `; only the newest ${now.commits.length} are listed, the rest on the compare page`;
  lines.push(head);
  for (const k of now.commits.slice().reverse()) {
    // 3000 is the most files GitHub lists for one commit: past it a match can be missing
    const big = k.capped ? '3000 or more files (GitHub lists no more: check the commit by hand)' : '3000 or more files (watched folders compared with the parent)';
    let l = `\`${k.sha}\` ${k.date}, ${k.files >= 3000 ? big : `${k.files} file(s)`}`;
    if (k.matched) {
      const m = k.matched.slice(0, 8).map((f) => `\`${f}\``).join(', ') + (k.matched.length > 8 ? ` and ${k.matched.length - 8} more` : '');
      l += k.matched.length ? `, **matching: ${m}**` : ', none matching';
    }
    const msg = k.message.split('\n').map((m) => `  > ${m}`).join('\n');
    lines.push(`${l}\n${msg}`);
  }
  return lines;
}

async function githubFile(e) {
  const text = await ghApi(`/repos/${e.repo}/contents/${e.path}${e.ref ? `?ref=${e.ref}` : ''}`, { raw: true });
  if (text === null) return { value: { missing: true } };
  const value = { matches: new RegExp(e.pattern, 'm').test(text) };
  if (e.hash) {
    const { createHash } = await import('node:crypto');
    value.hash = createHash('sha256').update(text).digest('hex').slice(0, 12);
  }
  return { value, label: `${e.repo}/${e.path}`, link: `https://github.com/${e.repo}/blob/HEAD/${e.path}` };
}

async function githubTags(e) {
  const list = await ghApi(`/repos/${e.repo}/tags?per_page=30`);
  return { value: Object.fromEntries(list.map((t) => [t.name, t.commit.sha.slice(0, 10)])) };
}

// optional 'match': a regular expression on the tag name; only matching
// releases are followed (e.g. one kind of release of a repository that
// publishes several)
async function githubReleases(e) {
  const list = await ghApi(`/repos/${e.repo}/releases?per_page=${e.match ? 50 : 15}`);
  const re = e.match ? new RegExp(e.match) : null;
  return {
    value: Object.fromEntries(
      list
        .filter((r) => !re || re.test(r.tag_name))
        .map((r) => [r.tag_name, (r.published_at ? r.published_at.slice(0, 10) : 'draft') + (r.prerelease ? ', prerelease' : '')]),
    ),
  };
}

// A web page or file that is not on GitHub (a download index, a checksum
// list): every match of 'match' (a regular expression, global) is followed;
// a new one is reported.
async function webIndex(e) {
  const res = await fetch(e.url, { headers: { 'User-Agent': 'upstream-watch (github.com/' + (REPO || 'local') + ')' }, signal: AbortSignal.timeout(60000) });
  if (!res.ok) throw new Error(`GET ${e.url}: HTTP ${res.status}`);
  const text = await res.text();
  const found = [...new Set([...text.matchAll(new RegExp(e.match, 'g'))].map((m) => m[0]))];
  return { value: Object.fromEntries(found.map((f) => [f, true])), link: e.url };
}

// A container image tag ('image': name:tag, as in build.env): the digest the
// registry gives for it now (the multi-architecture index), asked with HEAD
// and an anonymous token, so it counts as no pull. A registry moves a tag to
// a new build (security updates) without a new tag name; the images here are
// pinned by digest (build.env, "Base images"), so a move is reported with the
// digest pinned now.
const MANIFEST_TYPES = [
  'application/vnd.oci.image.index.v1+json',
  'application/vnd.docker.distribution.manifest.list.v2+json',
  'application/vnd.oci.image.manifest.v1+json',
  'application/vnd.docker.distribution.manifest.v2+json',
].join(', ');

function imageParts(image) {
  const at = image.lastIndexOf(':');
  const name = image.slice(0, at);
  const tag = image.slice(at + 1);
  const first = name.split('/')[0];
  if (name.includes('/') && (first.includes('.') || first.includes(':') || first === 'localhost'))
    return { registry: first, repo: name.slice(first.length + 1), tag };
  return { registry: 'registry-1.docker.io', repo: name.includes('/') ? name : `library/${name}`, tag };
}

// the digest the repository pins the image to: in build.env, or in the file
// the entry names as 'pinned_in' (an image only scripts run)
function pinnedDigest(image, file) {
  if (!fs.existsSync(file)) return null;
  const quoted = image.replace(/[.*+?^${}()|[\]\\/]/g, '\\$&');
  const m = fs.readFileSync(file, 'utf8').match(new RegExp(`(?:^|[=\\s"])${quoted}@(sha256:[0-9a-f]{64})`, 'm'));
  return m ? m[1] : null;
}

async function registryDigest(e) {
  const { registry, repo, tag } = imageParts(e.image);
  const url = `https://${registry}/v2/${repo}/manifests/${encodeURIComponent(tag)}`;
  const headers = { Accept: MANIFEST_TYPES, 'User-Agent': 'upstream-watch (github.com/' + (REPO || 'local') + ')' };
  let res = await fetch(url, { method: 'HEAD', headers, signal: AbortSignal.timeout(60000) });
  if (res.status === 401) {
    // anonymous token: Bearer realm="...",service="...",scope="..."
    const auth = res.headers.get('www-authenticate') || '';
    const param = (k) => (auth.match(new RegExp(`${k}="([^"]*)"`)) || [])[1];
    const realm = param('realm');
    if (!realm) throw new Error(`HEAD ${url}: 401 without a token realm`);
    const q = new URLSearchParams({ scope: param('scope') || `repository:${repo}:pull` });
    if (param('service')) q.set('service', param('service'));
    const tok = await http(`${realm}?${q}`);
    res = await fetch(url, { method: 'HEAD', headers: { ...headers, Authorization: `Bearer ${tok.token || tok.access_token}` }, signal: AbortSignal.timeout(60000) });
  }
  if (res.status === 404) return { value: { missing: true }, label: e.image };
  if (!res.ok) throw new Error(`HEAD ${url}: HTTP ${res.status}`);
  const digest = res.headers.get('docker-content-digest');
  if (!digest) throw new Error(`HEAD ${url}: no Docker-Content-Digest`);
  const pinned = pinnedDigest(e.image, e.pinned_in || 'build.env');
  return {
    value: { digest },
    label: `${e.image} at ${digest.slice(0, 19)}…${pinned ? (pinned === digest ? ' (the pinned digest)' : `; pinned: ${pinned.slice(0, 19)}…`) : ''}`,
  };
}

const HANDLERS = {
  'registry-digest': registryDigest,
  'patchwork-series': patchworkSeries,
  'patchwork-search': patchworkSearch,
  'github-item': githubItem,
  'github-search': githubSearch,
  'github-branches': githubBranches,
  'github-commits': githubCommits,
  'github-file': githubFile,
  'github-tags': githubTags,
  'github-releases': githubReleases,
  'web-index': webIndex,
};

// ── compare one entry's old and new snapshot; returns report lines ───────────

function diff(e, old, now) {
  const lines = [];
  const v = now.value;
  if (old === undefined) return lines; // new entry: baseline only
  switch (e.type) {
    case 'patchwork-series':
      if (old.version !== v.version) lines.push(`new version v${v.version} (was v${old.version})`);
      for (const [id, st] of Object.entries(v.states || {})) {
        if (!(id in (old.states || {}))) lines.push(`new patch ${now.names[id]}: ${st}`);
        else if (old.states[id] !== st) lines.push(`${short(now.names[id])}: ${old.states[id]} → ${st}`);
      }
      break;
    case 'patchwork-search':
    case 'github-search':
      for (const [id, st] of Object.entries(v)) {
        if (!(id in old)) lines.push(`new: ${now.items[id]}`);
        else if (old[id] !== st) lines.push(`changed (${old[id]} → ${st}): ${now.items[id]}`);
      }
      break;
    case 'github-item':
      if (old.state !== v.state) lines.push(`state ${old.state} → ${v.state}`);
      if (old.comments !== v.comments) lines.push(`${v.comments - old.comments} new comment(s)`);
      else if (old.updated !== v.updated && old.state === v.state) lines.push(`updated ${v.updated.slice(0, 10)}`);
      break;
    case 'github-branches':
    case 'github-tags':
    case 'github-releases':
      for (const [k, val] of Object.entries(v)) {
        if (!(k in old)) lines.push(`new ${e.type.replace('github-', '').replace(/(branch)es$|s$/, '$1')}: ${k} (${val})`);
        else if (e.type === 'github-branches' && old[k] !== val) lines.push(`branch ${k} moved ${old[k]} → ${val}`);
      }
      if (e.type === 'github-branches') for (const k of Object.keys(old)) if (!(k in v) && !(e.skip && new RegExp(e.skip).test(k))) lines.push(`branch ${k} removed`);
      break;
    case 'web-index':
      for (const k of Object.keys(v)) if (!(k in old)) lines.push(`new: ${k}`);
      break;
    case 'github-commits':
      if (old.head !== v.head) lines.push(...commitLines(e, now));
      break;
    case 'registry-digest':
      if (old.missing !== v.missing) lines.push(v.missing ? '**tag is gone** from the registry' : 'tag exists again');
      else if (old.digest !== v.digest) lines.push(`**tag moved** to \`${v.digest}\` (was \`${old.digest}\`): take the new digest where the image is pinned (${e.pinned_in || 'build.env'}), which rebuilds the images built on it`);
      break;
    case 'github-file':
      if (old.missing !== v.missing) lines.push(v.missing ? 'file is gone' : 'file exists again');
      else if (old.matches !== v.matches)
        lines.push(
          e.while_matching
            ? v.matches ? `pattern matches again (${e.while_matching})` : `**pattern no longer matches**: no longer true that ${e.while_matching}`
            : v.matches ? `**file now matches** \`${e.pattern}\`` : `file no longer matches \`${e.pattern}\``
        );
      else if (e.hash && old.hash !== v.hash) lines.push('file content changed');
      break;
  }
  return lines;
}

// ── issue holding the state ──────────────────────────────────────────────────

function encodeState(state) {
  return zlib.gzipSync(JSON.stringify(state)).toString('base64').replace(/(.{100})/g, '$1\n');
}
function decodeState(body) {
  const m = STATE_RE.exec(body || '');
  if (!m) return {};
  return JSON.parse(zlib.gunzipSync(Buffer.from(m[1].replace(/\n/g, ''), 'base64')).toString());
}

async function ensureLabel(name, color, description) {
  if (await ghApi(`/repos/${REPO}/labels/${name}`)) return;
  await ghApi(`/repos/${REPO}/labels`, { method: 'POST', body: { name, color, description } });
}

function issueBody(state, results, errors, when) {
  const rows = results
    .map(({ e, now }) => `| \`${e.id}\` | ${e.type} | ${e.row} | ${now.link ? `[link](${now.link})` : ''} |`)
    .join('\n');
  return [
    'Followed by `.github/workflows/upstream-watch.yml` from the list in `.github/upstream-watch.json`; tracker: `UPSTREAM-TRACKING.md`.',
    '',
    `Last run: ${when}. A change is posted as a comment and labels this issue \`${CHANGE_LABEL}\`. After updating UPSTREAM-TRACKING.md, remove that label (\`gh issue edit <n> --remove-label ${CHANGE_LABEL}\`). Keep this issue open: it holds the snapshot.`,
    errors.length ? `\nEntries that failed this run (kept at their last value):\n${errors.map((x) => `- \`${x}\``).join('\n')}` : '',
    '',
    '| Entry | Type | Tracker row | |',
    '|---|---|---|---|',
    rows,
    '',
    `<!-- upstream-watch-state\n${encodeState(state)}\n-->`,
  ].join('\n');
}

// ── main ─────────────────────────────────────────────────────────────────────

const cfg = JSON.parse(fs.readFileSync(CONFIG, 'utf8'));
let issue = null;
if (!DRY) {
  if (!TOKEN || !REPO) throw new Error('GITHUB_TOKEN and GITHUB_REPOSITORY are required (or DRY_RUN=1)');
  await ensureLabel(LABEL, '5319e7', 'Holds the upstream watch snapshot');
  await ensureLabel(CHANGE_LABEL, 'd93f0b', 'Upstream watch found changes not reviewed yet');
  const found = await ghApi(`/repos/${REPO}/issues?labels=${LABEL}&state=open&per_page=5`);
  issue = found && found.length ? found[0] : null;
}
const oldState = issue ? decodeState(issue.body) : DRY && fs.existsSync('upstream-watch-state.json') ? JSON.parse(fs.readFileSync('upstream-watch-state.json', 'utf8')) : {};

// ONLY=<id,id> limits a (dry) run to some entries, for testing; the others keep their snapshot
const only = process.env.ONLY ? process.env.ONLY.split(',') : null;
const newState = only ? { ...oldState } : {};
const results = [];
const errors = [];
const report = [];
for (const e of cfg.watch) {
  if (only && !only.includes(e.id)) continue;
  const handler = HANDLERS[e.type];
  if (!handler) throw new Error(`unknown type ${e.type} in entry ${e.id}`);
  const t0 = Date.now();
  try {
    const now = await handler(e, oldState[e.id]);
    console.error(`${e.id}: ok (${((Date.now() - t0) / 1000).toFixed(1)} s)`);
    newState[e.id] = now.value;
    results.push({ e, now });
    const lines = diff(e, oldState[e.id], now);
    if (lines.length) report.push(`### \`${e.id}\` (${e.row})\n${now.label ? `${now.label}${now.link ? ` — ${now.link}` : ''}\n` : ''}${lines.map((l) => `- ${l}`).join('\n')}`);
  } catch (err) {
    console.error(`${e.id}: ${err.message}`);
    errors.push(e.id);
    if (oldState[e.id] !== undefined) newState[e.id] = oldState[e.id];
    results.push({ e, now: {} });
  }
}

const when = new Date().toISOString().replace('T', ' ').slice(0, 16) + ' UTC';
const body = issueBody(newState, results, errors, when);
const comment = `Changes found ${when}:\n\n${report.join('\n\n')}\n\nNext: update the named rows of UPSTREAM-TRACKING.md (drop a patch whose "Drop when" is met, note contribution chances), then remove the label \`${CHANGE_LABEL}\`.`;

console.log(report.length ? comment : `No changes (${results.length} entries, ${errors.length} failed).`);
if (DRY) {
  fs.writeFileSync('upstream-watch-state.json', JSON.stringify(newState));
} else if (!issue) {
  await ghApi(`/repos/${REPO}/issues`, { method: 'POST', body: { title: TITLE, body, labels: [LABEL] } });
  console.log('Created the watch issue with the first snapshot (no changes reported on a first run).');
} else {
  await ghApi(`/repos/${REPO}/issues/${issue.number}`, { method: 'PATCH', body: { body } });
  if (report.length) {
    await ghApi(`/repos/${REPO}/issues/${issue.number}/comments`, { method: 'POST', body: { body: comment } });
    await ghApi(`/repos/${REPO}/issues/${issue.number}/labels`, { method: 'POST', body: { labels: [CHANGE_LABEL] } });
  }
}
if (errors.length === cfg.watch.length) process.exit(1);
