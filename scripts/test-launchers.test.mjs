import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { copyFile, mkdtemp, mkdir, readdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

const scripts = path.dirname(fileURLToPath(import.meta.url));
const names = (await readdir(scripts)).filter(name => name.endsWith('.ps1'));

for (const name of names) {
  for (const failure of [false, true]) {
    test(`${name}: window stays open after ${failure ? 'failure' : 'success'}`, { timeout: 20_000 }, async () => {
      const fixture = await mkdtemp(path.join(tmpdir(), 'docflow launchers '));
      let child;
      try {
        const directory = path.join(fixture, 'scripts');
        await mkdir(directory);
        const launcher = path.join(directory, name.replace(/\.ps1$/, '.cmd'));
        await copyFile(path.join(scripts, path.basename(launcher)), launcher);
        await writeFile(path.join(directory, name), `
Write-Output "READY|$PWD|$($args -join '|')"
${failure ? "throw 'EXPECTED_TEST_FAILURE'" : ''}
`);
        child = spawn(process.env.ComSpec ?? 'cmd.exe', ['/d', '/s', '/c', `""${launcher}" -Value "value with spaces""`], {
          cwd: tmpdir(), windowsHide: true, windowsVerbatimArguments: true, stdio: ['pipe', 'pipe', 'pipe'],
        });
        let output = '';
        let closed = false;
        child.on('close', () => { closed = true; });
        const ready = new Promise((resolve, reject) => {
          const collect = chunk => {
            output += chunk.toString();
            if (output.includes(`READY|${fixture}|-Value|value with spaces`) &&
                (!failure || output.includes('EXPECTED_TEST_FAILURE'))) resolve();
          };
          child.stdout.on('data', collect);
          child.stderr.on('data', collect);
          child.once('error', reject);
          child.once('close', () => reject(new Error(`Window closed early: ${output}`)));
        });
        await Promise.race([
          ready,
          new Promise((_, reject) => {
            const timer = setTimeout(() => reject(new Error(`Launcher did not run: ${output}`)), 10_000);
            timer.unref();
          }),
        ]);
        await new Promise(resolve => setTimeout(resolve, 300));
        assert.equal(closed, false, output);
        child.stdin.end('exit\r\n');
        await new Promise(resolve => child.once('close', resolve));
      } finally {
        if (child && child.exitCode === null) {
          child.stdin.end('exit\r\n');
          child.kill();
        }
        assert.ok(path.resolve(fixture).startsWith(path.resolve(tmpdir()) + path.sep));
        await rm(fixture, { recursive: true, force: true });
      }
    });
  }
}
