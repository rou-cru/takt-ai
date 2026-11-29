// The Go coordinator supplies private projection paths, never model arguments.
import { SandboxManager, getDefaultWritePaths } from '@anthropic-ai/sandbox-runtime';
import { execFileSync } from 'node:child_process';
import { isAbsolute } from 'node:path';

// QUOTED_QUOTE closes a single-quoted shell word, emits a literal quote and reopens it.
const QUOTED_QUOTE = String.raw`'\''`;
const quote = s => `'${s.replaceAll("'", QUOTED_QUOTE)}'`;

// SHELL_ESCAPED_DESCENDANTS is the status a supervised command exits with when a
// descendant outlived it: nothing confirms the projection is settled, so the
// delta must stay unimported.
export const SHELL_ESCAPED_DESCENDANTS = 121;

// DESCENDANT_SWEEPS bounds the wait for the process group to disappear, at one
// tenth of a second each.
const DESCENDANT_SWEEPS = 30;

// proxyAllowlist is the allowlist the shared network proxy was started with. The
// proxy filters by it, not by a call's own list, so a different list restarts it.
let proxyAllowlist;

// proxyRestarts orders proxy restarts: each runs after the previous one
// settles, so concurrent wraps never initialize the proxy at the same time.
let proxyRestarts = Promise.resolve();

// restrictNetwork starts the proxy that lets a sandboxed command reach only the
// allowed domains. Without it the sandbox leaves the network unrestricted.
function restrictNetwork(allowedDomains) {
  const key = JSON.stringify(allowedDomains);
  const restart = proxyRestarts.then(async () => {
    if (proxyAllowlist === key) return;
    if (proxyAllowlist !== undefined) {
      // Forget the old list first: a failed restart must start again, never
      // be skipped as already running.
      proxyAllowlist = undefined;
      await SandboxManager.reset();
    }
    await SandboxManager.initialize({
      network: { allowedDomains, deniedDomains: [], strictAllowlist: true },
      filesystem: { denyRead: [], allowWrite: [], denyWrite: [] },
    });
    proxyAllowlist = key;
  });
  // A failed restart reaches its caller; the next one still runs.
  proxyRestarts = restart.catch(() => {});
  return restart;
}

let bwrapProbe;

function verifyBubblewrap() {
  if (process.platform !== 'linux') return;
  if (bwrapProbe === undefined) {
    try {
      execFileSync('bwrap', ['--ro-bind', '/', '/', '/bin/true'], { stdio: 'ignore' });
      bwrapProbe = null;
    } catch (err) {
      const detail = err instanceof Error ? err.message : String(err);
      bwrapProbe = new Error(`Takt sandbox: bubblewrap cannot create user namespaces under this runtime profile (${detail}); set TAKT_SANDBOX_MODE=host-isolated when process/network isolation is provided by the host`);
    }
  }
  if (bwrapProbe) throw bwrapProbe;
}

export async function wrap(command, { writable, scratch, protectedPaths = [], privatePaths = [], unreadablePaths = [], readablePaths = [], allowedDomains, callID, mode = 'bubblewrap' }) {
  if (mode !== 'bubblewrap' && mode !== 'host-isolated') {
    throw new Error(`Takt sandbox: unsupported sandbox mode ${String(mode)}`);
  }
  if (!callID || !scratch || !writable?.length || !(protectedPaths.length || privatePaths.length) ||
      [...writable, scratch, ...protectedPaths, ...privatePaths, ...unreadablePaths, ...readablePaths].some(p => !isAbsolute(p) || /[*?[\]]/.test(p))) {
    throw new Error('Takt sandbox: explicit absolute literal paths and call ID required');
  }
  if (mode === 'host-isolated') {
    // Process/network isolation is delegated to the host perimeter (PR-HAR-10);
    // VFS projection, scratch TMPDIR, env scrubbing, and process-group supervision remain active.
    return `export TMPDIR=${quote(scratch)}; ${command}`;
  }
  if (!['darwin', 'linux'].includes(process.platform) || !['arm64', 'x64'].includes(process.arch)) {
    throw new Error('Takt sandbox: unsupported target; no direct-shell fallback');
  }
  const deps = await SandboxManager.checkDependenciesAsync();
  if (deps.errors.length) throw new Error(`Takt sandbox dependencies: ${deps.errors.join(', ')}`);
  verifyBubblewrap();
  // SRT grants shared temp/log directories by default. They are NOT private
  // scratch and must be carved out explicitly. Device stdio is retained.
  if (allowedDomains !== undefined) await restrictNetwork(allowedDomains);
  const denyDefaults = getDefaultWritePaths().filter(p => !p.startsWith('/dev/'));
  // SRT points TMPDIR at its own default, which is denied above; the export
  // runs inside the sandbox, after SRT's environment, so the scratch wins.
  return SandboxManager.wrapWithSandbox(`export TMPDIR=${quote(scratch)}; ${command}`, '/bin/sh', {
    filesystem: {
      allowWrite: [...writable, scratch],
      denyWrite: [...protectedPaths, ...privatePaths, ...denyDefaults],
      // Unreadable paths are denied for reading only, so a write grant inside
      // them, such as the call's own sandbox root, still holds: a write denial
      // there would win over it.
      denyRead: [...privatePaths, ...unreadablePaths],
      allowRead: [scratch, ...readablePaths],
    },
    // Network is restricted only when the user configured an allowlist: absent
    // means unrestricted, and [] would block every domain.
    ...(allowedDomains !== undefined && { network: { allowedDomains } }),
  }, undefined, { commandId: callID });
}

// supervise runs the wrapped command in its own process group, so a cancellation
// reaches every descendant, and records the status at confirmPath only once the
// group is gone. Without that record the coordinator refuses to import the
// delta: a surviving process could still be writing into the projection.
export function supervise(wrapped, confirmPath) {
  const confirm = `'${confirmPath.replaceAll("'", QUOTED_QUOTE)}'`;
  // Monitor mode is switched off again once the job exists: it is only needed to
  // give the command its own process group, and leaving it on would print job
  // notices into the command's own stderr.
  return `set -m; { ${wrapped}; } & __takt_group=$!; set +m; ` +
    `trap 'kill -TERM -$__takt_group 2>/dev/null' INT TERM HUP; ` +
    `wait $__takt_group; __takt_status=$?; ` +
    `kill -TERM -$__takt_group 2>/dev/null; __takt_sweep=0; ` +
    `while kill -0 -$__takt_group 2>/dev/null; do ` +
    `__takt_sweep=$((__takt_sweep+1)); ` +
    `[ $__takt_sweep -gt ${DESCENDANT_SWEEPS} ] && exit ${SHELL_ESCAPED_DESCENDANTS}; ` +
    `kill -KILL -$__takt_group 2>/dev/null; sleep 0.1; done; ` +
    `printf %s "$__takt_status" > ${confirm}; exit $__takt_status`;
}
