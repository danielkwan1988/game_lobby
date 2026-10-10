import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';

const root = fileURLToPath(new URL('..', import.meta.url));
const temp = mkdtempSync(join(tmpdir(), 'native-rules-'));
try {
  for (const [project, tests] of [
    ['upside-down-world', ['engine', 'revision', 'resonance', 'turn-history']],
    ['entropy-war', ['engine']],
  ]) {
    const output = join(temp, `${project}.ndjson`);
    const run = spawnSync(process.execPath, [
      `--experimental-loader=${join(root, 'scripts/capture-rule-fixtures.mjs')}`,
      '--test', '--test-reporter=dot', ...tests.map(t => `tests/${t}.test.js`),
    ], { cwd: resolve(root, '..', project), env: { ...process.env, RULE_FIXTURES: output }, stdio: 'inherit' });
    if (run.status !== 0) throw new Error(`${project}: reference suite failed`);
    const all = new Set(readFileSync(output, 'utf8').trim().split('\n'));
    const data = gzipSync([...all].join('\n') + '\n', { level: 9 });
    writeFileSync(resolve(root, '..', project, 'service/testdata/original-rules.ndjson.gz'), data);
    console.log(`${project}: captured ${all.size} transitions; ${data.length} compressed bytes`);
  }
} finally {
  rmSync(temp, { recursive: true, force: true });
}
