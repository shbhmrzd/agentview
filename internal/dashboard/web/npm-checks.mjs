// npm delegates to a package script. A successful script alone tells us
// nothing about whether a runner actually executed any tests.
export function npmCommand(command) {
  const match = /^npm (?:test|t|run (test(?::[a-zA-Z0-9_-]+)*))(?: -- (.+))?$/.exec(command);
  if (!match) return;
  const scope = {runner:'npm', target:match[1] || 'test'};
  if (match[2]) {
    for (const arg of match[2].split(' ')) {
      if (['--run','--runInBand','--ci','--watch=false'].includes(arg)) continue;
      if (scope.run || !/^(?:\.\/)?[a-zA-Z0-9_][\w.-]*(?:\/[a-zA-Z0-9_][\w.-]*)*$/.test(arg)) return;
      scope.run = arg;
    }
  }
  return scope;
}

// Require the complete Node TAP or spec counts, including skips and TODOs.
function nodeCounts(rows) {
  const keys = ['tests','suites','pass','fail','cancelled','skipped','todo'];
  if (rows.length !== keys.length) return;
  const counts = {};
  for (const [i, row] of rows.entries()) {
    const parts = row.split(' ');
    if (parts.length !== 3 || parts[0] !== rows[0][0] || parts[1] !== keys[i] ||
        !/^\d{1,9}$/.test(parts[2])) return;
    counts[keys[i]] = Number(parts[2]);
  }
  const {tests, pass, fail, cancelled, skipped, todo} = counts;
  if (tests === pass + fail + cancelled + skipped + todo) return {passed:pass, failed:fail + cancelled};
}

// Jest separates outcomes with commas and Vitest uses pipes. Verify each
// total so a partial line or a repeated outcome cannot establish a pass.
function totals(line, jest) {
  const summary = jest ? /^(?:(.+), )?(\d{1,9}) total$/.exec(line)
    : /^(.+) \((\d{1,9})\)$/.exec(line);
  if (!summary) return;
  const counts = new Map();
  let total = 0;
  if (summary[1]) {
    for (const item of summary[1].split(jest ? ', ' : ' | ')) {
      const m = /^(\d{1,9}) (passed|failed|skipped|todo)$/.exec(item);
      if (!m || counts.has(m[2])) return;
      counts.set(m[2], Number(m[1]));
      total += Number(m[1]);
    }
  }
  if (total === Number(summary[2])) {
    return {passed:counts.get('passed') || 0, failed:counts.get('failed') || 0};
  }
}

function testCounts(rows) {
  if (/^[#ℹ] /.test(rows[0])) return nodeCounts(rows);
  if (rows.length !== 2) return;
  // Playwright's list reporter. Require every announced test to pass.
  if (rows[0].startsWith('Running ')) {
    const announced = /^Running ([1-9]\d{0,8}) tests? using [1-9]\d* workers?$/.exec(rows[0]);
    const done = /^([1-9]\d{0,8}) passed \(\d+(?:\.\d+)?(?:ms|s|m|h)\)$/.exec(rows[1]);
    if (announced && done && announced[1] === done[1]) return {passed:Number(done[1]),failed:0};
    return;
  }
  const jest = rows[0].startsWith('Test Suites:');
  const files = (jest ? /^Test Suites:\s+(.+)$/ : /^Test Files\s+(.+)$/).exec(rows[0]);
  const tests = (jest ? /^Tests:\s+(.+)$/ : /^Tests\s+(.+)$/).exec(rows[1]);
  if (!files || !tests) return;
  const suites = totals(files[1], jest), results = totals(tests[1], jest);
  if (!suites || !results || (results.passed && !suites.passed)) return;
  return {passed:results.passed, failed:results.failed + suites.failed};
}

export function npmSummary(text) {
  const lines = {ok:0, cached:0, noFiles:0, noTests:0, failed:0};
  const rows = [];
  let failureMarker = false, cached = false;
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.replace(/\x1b\[[\d;]*m/g, '').trim();
    if (/^[#ℹ] (?:tests|suites|pass|fail|cancelled|skipped|todo)\b/.test(line) ||
        /^(?:Test Suites:|Tests:|Test Files\s+\d|Tests\s+\d|Running \d+ tests? using |[0-9]+ passed \()/.test(line)) {
      rows.push(line);
    }
    if (/^(?:FAIL(?:ED)?\b|not ok\b|Bail out!|✖|✘|✗|× |Error:|npm (?:ERR!|error\b)|ELIFECYCLE\b)/.test(line) ||
        /^(?:[#ℹ] (?:fail|cancelled) [1-9]|Errors\s+[1-9]|[1-9]\d* (?:flaky|did not run)\b)/.test(line) ||
        /\b[1-9]\d* (?:failed|failing|(?:unhandled )?errors?)\b|[\r\x1b]/.test(line)) failureMarker = true;
    if (/^No tests found(?:, exiting with code [01])?$/.test(line)) lines.noTests++;
    if (/^No test files found(?:, exiting with code [01])?$/.test(line)) lines.noFiles++;
    if (/\bcache hit\b|restored from cache|^Cached:\s+[1-9]|FULL TURBO|\[(?:local|remote) cache\b|read the output from (?:the )?cache/i.test(line)) cached = true;
  }
  const result = testCounts(rows);
  if (result?.failed) lines.failed++;
  else if (result?.passed) {
    if (lines.noFiles || lines.noTests) failureMarker = true;
    if (cached) lines.cached++;
    else lines.ok++;
  } else if (result) lines.noTests++;
  return {lines, failureMarker};
}
