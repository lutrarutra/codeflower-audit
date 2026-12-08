import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { cpSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

const audit = fileURLToPath(new URL('../gather/codeflower-audit-gather', import.meta.url));
const fixtures = fileURLToPath(new URL('./fixtures/', import.meta.url));

// A Python with PyYAML: CODEFLOWER_AUDIT_PYTHON, or a venv made once with uv.
function findPython() {
  if (process.env.CODEFLOWER_AUDIT_PYTHON) return process.env.CODEFLOWER_AUDIT_PYTHON;
  if (spawnSync('uv', ['--version']).status !== 0) return null;
  const venv = join(tmpdir(), 'codeflower-audit-test-venv');
  const python = join(venv, 'bin', 'python');
  const ready = () => spawnSync(python, ['-c', 'import yaml']).status === 0;
  if (!ready()) {
    spawnSync('uv', ['venv', '-q', '--python', '3.13', venv]);
    spawnSync('uv', ['pip', 'install', '-q', '--python', python, 'pyyaml']);
  }
  return ready() ? python : null;
}

const python = findPython();
const skip = python ? false : 'needs uv, or CODEFLOWER_AUDIT_PYTHON with pyyaml';

function setup(t, extraEnv = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'codeflower-audit-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const env = { ...process.env, CODEFLOWER_IMAGE_REF: 'codeflower-sandbox:test', CODEFLOWER_IMAGE_ID: 'sha256:abc' };
  delete env.CODEFLOWER_SHOW_SOCKET;
  delete env.CODEFLOWER_AUDIT_REGISTRY;
  Object.assign(env, extraEnv);
  const run = (...args) => spawnSync(python, ['-I', audit, ...args], { env, encoding: 'utf8', cwd: dir });
  // Async, for commands that talk to servers running in this process.
  const runAsync = (...args) =>
    new Promise((resolve) => {
      const child = spawn(python, ['-I', audit, ...args], { env, cwd: dir });
      let stdout = '';
      let stderr = '';
      child.stdout.on('data', (chunk) => (stdout += chunk));
      child.stderr.on('data', (chunk) => (stderr += chunk));
      child.on('close', (status) => resolve({ status, stdout, stderr }));
    });
  return { dir, env, run, runAsync };
}

function copyFixture(dir, name, as = name) {
  cpSync(join(fixtures, name), join(dir, as), { recursive: true });
  return join(dir, as);
}

const ok = (result) => assert.equal(result.status, 0, `${result.stdout}\n${result.stderr}`);

// What a sealed audit's audit.json holds of the facts compare and lookup read (codeflower audit score
// writes the real one; it is Go, in the app).
function writeAuditJson(folder) {
  const script = `import json, sys, yaml
paper = yaml.safe_load(open(sys.argv[1] + "/paper.yaml"))
targets = yaml.safe_load(open(sys.argv[1] + "/targets.yaml"))
json.dump({"audit": 1, "rubric": 1, "paper": {"doi": paper["doi"]}, "audited": str(paper.get("audited")),
           "auditor": paper.get("auditor") or {}, "targets": targets}, open(sys.argv[1] + "/audit.json", "w"))`;
  const result = spawnSync(python, ['-c', script, folder], { encoding: 'utf8' });
  assert.equal(result.status, 0, result.stderr);
}

test('compare flags differing outcomes and values, and keeps the explanations', { skip }, (t) => {
  const { dir, run } = setup(t);
  copyFixture(dir, 'good');
  const other = copyFixture(dir, 'good', 'other');
  const targets = readFileSync(join(other, 'targets.yaml'), 'utf8');
  writeFileSync(join(other, 'targets.yaml'), targets
    .replace('evidence: {path: results/fig1b/clusters.tsv, values: {clusters: 8}}', 'evidence: {path: results/fig1b/clusters.tsv, values: {clusters: 11}}')
    .replace('  outcome: close\n', '  outcome: inconsistent\n  gaps: [results-differ]\n'));
  writeAuditJson(other);
  ok(run('compare', '--dir', 'good', 'other'));
  const consistency = readFileSync(join(dir, 'good', 'consistency.yaml'), 'utf8');
  assert.match(consistency, /target: fig1b\n {2}attempt: other\n {2}kind: disagree-values/);
  assert.match(consistency, /target: table1\n {2}attempt: other\n {2}kind: disagree-outcome/);
  writeFileSync(join(dir, 'good', 'consistency.yaml'), consistency
    .replace(/kind: disagree-values\n/, 'kind: disagree-values\n  resolution: explained\n  explanation: they clustered at another resolution\n'));
  ok(run('compare', '--dir', 'good', 'other'));
  const again = readFileSync(join(dir, 'good', 'consistency.yaml'), 'utf8');
  assert.match(again, /resolution: explained\n {2}explanation: they clustered at another resolution/);
  const paper = readFileSync(join(dir, 'good', 'paper.yaml'), 'utf8');
  assert.match(paper, /compared: '?\d{4}-/);
  // What this audit found before reading the other one, and the other one, now readable.
  assert.match(paper, /blind_outcomes:\n {4}fig1b: exact\n {4}table1: close\n {4}claim-1: consistent/);
  const saved = readdirSync(join(dir, 'good', 'earlier'));
  assert.equal(saved.length, 1);
  assert.match(readFileSync(join(dir, 'good', 'earlier', saved[0]), 'utf8'), /"outcome": "inconsistent"/);
});

test('compare reads the values of this audit from its pipeline, not only from targets.yaml', { skip }, (t) => {
  const { dir, run } = setup(t);
  const good = copyFixture(dir, 'good');
  const other = copyFixture(dir, 'good', 'other');
  writeAuditJson(other);
  // The values are not typed: a step of the pipeline wrote them.
  const targets = readFileSync(join(good, 'targets.yaml'), 'utf8');
  writeFileSync(join(good, 'targets.yaml'), targets.replace(', values: {clusters: 8}}', '}'));
  const paper = readFileSync(join(good, 'paper.yaml'), 'utf8');
  writeFileSync(join(good, 'paper.yaml'), paper.replace(/^pipeline:.*$/m, 'pipeline: pipelines/atlas'));
  const values = join(dir, 'pipelines', 'atlas', 'results', 'fig1b');
  mkdirSync(values, { recursive: true });
  writeFileSync(join(values, 'values.json'), '{"clusters": 12}');
  ok(run('compare', '--dir', 'good', 'other'));
  const consistency = readFileSync(join(good, 'consistency.yaml'), 'utf8');
  assert.match(consistency, /target: fig1b\n {2}attempt: other\n {2}kind: disagree-values/);
  assert.match(consistency, /clusters:\n {4}- 12(\.0)?\n {4}- 8/);
});

test('compare waits until every outcome is reviewed, and names outcomes changed after it', { skip }, (t) => {
  const { dir, run } = setup(t);
  copyFixture(dir, 'good');
  const other = copyFixture(dir, 'good', 'other');
  writeAuditJson(other);
  const targets = join(dir, 'good', 'targets.yaml');
  const reviewed = readFileSync(targets, 'utf8');
  writeFileSync(targets, reviewed.replace('  review: agreed\n', ''));
  const early = run('compare', '--dir', 'good', 'other');
  assert.notEqual(early.status, 0);
  assert.match(early.stderr, /your own audit is not done: .*fig1b/);
  assert.throws(() => readdirSync(join(dir, 'good', 'earlier')));
  assert.doesNotMatch(readFileSync(join(dir, 'good', 'paper.yaml'), 'utf8'), /blind_outcomes/);

  writeFileSync(targets, reviewed);
  ok(run('compare', '--dir', 'good', 'other'));
  writeFileSync(targets, reviewed.replace('  outcome: exact\n', '  outcome: close\n'));
  const again = run('compare', '--dir', 'good', 'other');
  ok(again);
  assert.match(again.stdout, /fig1b: outcome changed after comparing \(exact -> close\)/);
  // The snapshot stays the one taken before the first comparison.
  assert.match(readFileSync(join(dir, 'good', 'paper.yaml'), 'utf8'), /blind_outcomes:\n {4}fig1b: exact/);
});

test('lookup records where earlier audits are, not what they found', { skip }, (t) => {
  const { dir, run } = setup(t, { CODEFLOWER_AUDIT_GITHUB_API: 'http://127.0.0.1:9' });
  copyFixture(dir, 'good');
  const earlier = copyFixture(dir, 'good', 'earlier-run');
  writeAuditJson(earlier);
  const result = run('lookup', '--dir', 'good', '10.1234/example.2021.001', '--from', earlier);
  ok(result);
  assert.match(result.stdout, /1 earlier audit\(s\) of this paper found\. Do not open them/);
  assert.doesNotMatch(result.stdout, /fig1b|targets/);
  assert.throws(() => readdirSync(join(dir, 'good', 'earlier')));
  const paper = readFileSync(join(dir, 'good', 'paper.yaml'), 'utf8');
  assert.ok(paper.includes(`source: ${earlier}`), paper);
  assert.doesNotMatch(paper, /statement|clusters: 8/);
});

// The registry's contract (codeflower-registry, routes/api/papers.py): GET /api/papers/{encoded DOI}.json
// answers {doi, attempts: [{audit_url, repo, commit, root, level, ...}]}, and audit_url serves the verified
// audit.json; lookup prefers it to the repo, whose HEAD may have moved since the registry verified it.
test('lookup reads earlier audits the registry lists, from their verified audit.json', { skip }, async (t) => {
  const earlierDir = join(mkdtempSync(join(tmpdir(), 'codeflower-audit-registry-')), 'earlier');
  t.after(() => rmSync(join(earlierDir, '..'), { recursive: true, force: true }));
  cpSync(join(fixtures, 'good'), earlierDir, { recursive: true });
  writeAuditJson(earlierDir);
  const auditJson = readFileSync(join(earlierDir, 'audit.json'));
  const requests = [];
  const server = createServer((req, res) => {
    requests.push(req.url);
    const base = `http://127.0.0.1:${server.address().port}`;
    if (req.url === '/api/papers/10.1234%2Fexample.2021.001.json') {
      res.writeHead(200, { 'content-type': 'application/json' });
      res.end(JSON.stringify({
        doi: '10.1234/example.2021.001',
        attempts: [{
          audit_url: `${base}/api/audits/a1/audit.json`,
          repo: 'https://github.com/someone/audit-10-1234-example',
          commit: 'c'.repeat(40),
          root: 'd'.repeat(64),
          level: 'sealed',
          reproduction_url: null,
          submitted: '2026-11-25T00:00:00Z',
        }],
      }));
    } else if (req.url === '/api/audits/a1/audit.json') {
      res.writeHead(200, { 'content-type': 'application/json' });
      res.end(auditJson);
    } else if (req.url.startsWith('/search/repositories')) {
      res.writeHead(200, { 'content-type': 'application/json' });
      res.end(JSON.stringify({ items: [] }));
    } else {
      res.writeHead(404);
      res.end();
    }
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const base = `http://127.0.0.1:${server.address().port}`;
  const { dir, runAsync } = setup(t, { CODEFLOWER_AUDIT_REGISTRY: `${base}/`, CODEFLOWER_AUDIT_GITHUB_API: base });
  copyFixture(dir, 'good');

  ok(await runAsync('lookup', '--dir', 'good', '10.1234/example.2021.001'));
  assert.ok(requests.includes('/api/papers/10.1234%2Fexample.2021.001.json'), requests.join('\n'));
  assert.ok(requests.includes('/api/audits/a1/audit.json'), requests.join('\n'));
  assert.throws(() => readdirSync(join(dir, 'good', 'earlier')));
  assert.match(readFileSync(join(dir, 'good', 'paper.yaml'), 'utf8'), /source: http:\/\/127\.0\.0\.1:\d+\/api\/audits\/a1\/audit\.json/);
});

test('lookup goes on without the registry when it does not answer', { skip }, async (t) => {
  const { dir, runAsync } = setup(t, {
    CODEFLOWER_AUDIT_REGISTRY: 'http://127.0.0.1:9',
    CODEFLOWER_AUDIT_GITHUB_API: 'http://127.0.0.1:9',
  });
  copyFixture(dir, 'good');
  const result = await runAsync('lookup', '--dir', 'good', '10.1234/example.2021.001');
  ok(result);
  assert.match(result.stderr, /Registry lookup skipped/);
  assert.match(result.stdout, /No earlier audits of this paper found/);
});

test('init fetches metadata and open-access text, and finds data and code leads', { skip }, async (t) => {
  const xml = `<article><front><article-meta><title-group><article-title>An atlas</article-title></title-group>
    <abstract><p>We map cells.</p></abstract></article-meta></front><body><sec><title>Results</title>
    <p>Data are in GEO (GSE123456) and code at https://github.com/example/atlas.</p>
    <fig><label>Figure 1</label><caption><p>UMAP of 8 clusters.</p></caption></fig></sec></body></article>`;
  const server = createServer((request, response) => {
    const json = (body) => response.end(JSON.stringify(body));
    if (request.url.startsWith('/crossref/works/')) json({ message: { title: ['An <i>atlas</i>'], author: [{ given: 'Ada', family: 'Example' }], issued: { 'date-parts': [[2021]] }, 'container-title': ['Example Biology'] } });
    else if (request.url.startsWith('/openalex/works/')) json({ ids: { pmcid: 'https://www.ncbi.nlm.nih.gov/pmc/articles/PMC123' }, open_access: { oa_url: 'https://example.org/atlas' }, best_oa_location: { license: 'cc-by' } });
    else if (request.url === '/epmc/PMC123/fullTextXML') response.end(xml);
    else if (request.url.startsWith('/github/search/')) json({ items: [] });
    else {
      response.statusCode = 404;
      response.end();
    }
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const base = `http://127.0.0.1:${server.address().port}`;
  const { dir, runAsync } = setup(t, {
    CODEFLOWER_AUDIT_CROSSREF: `${base}/crossref`,
    CODEFLOWER_AUDIT_OPENALEX: `${base}/openalex`,
    CODEFLOWER_AUDIT_EUROPEPMC: `${base}/epmc`,
    CODEFLOWER_AUDIT_GITHUB_API: `${base}/github`
  });
  ok(await runAsync('init', 'https://doi.org/10.1234/Example.2021.001'));
  const paper = readFileSync(join(dir, 'audit', 'paper.yaml'), 'utf8');
  assert.match(paper, /doi: 10\.1234\/example\.2021\.001/);
  assert.match(paper, /title: An atlas/);
  assert.match(paper, /license: cc-by/);
  const text = readFileSync(join(dir, 'audit', 'source', 'fulltext.md'), 'utf8');
  assert.match(text, /\*\*Figure 1\.\*\* UMAP of 8 clusters\./);
  const leads = readFileSync(join(dir, 'audit', 'source', 'leads.yaml'), 'utf8');
  assert.match(leads, /GSE123456/);
  assert.match(leads, /https:\/\/github\.com\/example\/atlas/);
});

test('init asks the user for the PDF when a bot check or paywall answers instead', { skip }, async (t) => {
  const server = createServer((request, response) => {
    const json = (body) => response.end(JSON.stringify(body));
    if (request.url.startsWith('/crossref/works/')) json({ message: { title: ['Closed'] } });
    else if (request.url.startsWith('/openalex/works/')) json({ ids: {}, best_oa_location: { pdf_url: `http://127.0.0.1:${server.address().port}/paper.pdf` } });
    else if (request.url === '/paper.pdf') response.end('<html><body>Verify you are human</body></html>');
    else if (request.url.startsWith('/github/search/')) json({ items: [] });
    else {
      response.statusCode = 404;
      response.end();
    }
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const base = `http://127.0.0.1:${server.address().port}`;
  const { dir, runAsync } = setup(t, {
    CODEFLOWER_AUDIT_CROSSREF: `${base}/crossref`,
    CODEFLOWER_AUDIT_OPENALEX: `${base}/openalex`,
    CODEFLOWER_AUDIT_GITHUB_API: `${base}/github`
  });
  const result = await runAsync('init', '10.1234/closed');
  ok(result);
  assert.match(result.stdout, /Ask the user to download the PDF and its supplements in their own browser/);
  assert.match(result.stdout, /Do not try to get past paywalls or bot checks/);
  assert.match(result.stdout, /sent a web page, not the PDF \(a paywall or bot check\)/);
  assert.throws(() => readFileSync(join(dir, 'audit', 'source', 'paper.pdf')));
});
